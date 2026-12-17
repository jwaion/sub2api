//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

const meterMessageStart = `{"type":"message_start","message":{"usage":{"input_tokens":2,"output_tokens":1,"cache_read_input_tokens":85240,"cache_creation_input_tokens":50,"cache_creation":{"ephemeral_5m_input_tokens":30,"ephemeral_1h_input_tokens":20}}}}`

func TestAnthropicStreamMeterCumulativeUsage(t *testing.T) {
	var m anthropicStreamMeter
	m.observe("message_start", meterMessageStart)
	before := m.snapshot()
	require.True(t, before.InputKnown && before.OutputKnown && before.CacheReadKnown && before.CacheCreationKnown)
	require.True(t, before.CacheCreation5mKnown && before.CacheCreation1hKnown)
	require.False(t, before.Final || before.Invalid || before.DeltaOutput)
	m.observe("message_delta", `{"type":"message_delta","usage":{"output_tokens":420}}`)
	m.observe("", `{"type":"message_delta","delta":{"stop_reason":null},"usage":{"output_tokens":420}}`)
	require.Equal(t, 420, m.snapshot().Usage.OutputTokens)
	require.True(t, m.snapshot().DeltaOutput)
	require.False(t, m.snapshot().Final)
	m.observe("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":16493,"input_tokens":0,"cache_read_input_tokens":0}}`)
	final := m.snapshot()
	require.True(t, final.Final, "valid final delta without message_stop")
	require.Equal(t, 2, final.Usage.InputTokens)
	require.Equal(t, 16493, final.Usage.OutputTokens)
	require.Equal(t, 85240, final.Usage.CacheReadInputTokens)
	require.Equal(t, 50, final.Usage.CacheCreationInputTokens)
	require.Equal(t, 30, final.Usage.CacheCreation5mTokens)
	require.Equal(t, 20, final.Usage.CacheCreation1hTokens)
	require.Equal(t, 1, before.Usage.OutputTokens, "snapshot must not change during drain")
	m.observe("message_stop", `{"type":"message_stop"}`)
	require.Equal(t, final, m.snapshot())
}

func TestAnthropicStreamMeterTerminalEvidence(t *testing.T) {
	t.Run("sparse terminal zero preserves cumulative usage until stop or a real update", func(t *testing.T) {
		var m anthropicStreamMeter
		m.observe("", meterMessageStart)
		m.observe("", `{"type":"message_delta","usage":{"output_tokens":13}}`)
		m.observe("", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0,"cache_read_input_tokens":85241}}`)
		s := m.snapshot()
		require.Equal(t, 13, s.Usage.OutputTokens)
		require.Equal(t, 85241, s.Usage.CacheReadInputTokens)
		require.False(t, s.Final)
		stopped := m
		stopped.observe("", `{"type":"message_stop"}`)
		require.True(t, stopped.snapshot().Final)
		require.Equal(t, 13, stopped.snapshot().Usage.OutputTokens)
		m.observe("", `{"type":"message_delta","usage":{"output_tokens":19}}`)
		require.True(t, m.snapshot().Final)
		require.Equal(t, 19, m.snapshot().Usage.OutputTokens)
	})
	t.Run("stop reason precedes last count", func(t *testing.T) {
		var m anthropicStreamMeter
		m.observe("", meterMessageStart)
		m.observe("", `{"type":"message_delta","usage":{"output_tokens":7}}`)
		m.observe("", `{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`)
		require.False(t, m.snapshot().Final)
		m.observe("", `{"type":"message_delta","usage":{"output_tokens":128000}}`)
		require.True(t, m.snapshot().Final)
		require.Equal(t, 128000, m.snapshot().Usage.OutputTokens)
	})
	t.Run("message stop confirms cumulative zero", func(t *testing.T) {
		var m anthropicStreamMeter
		m.observe("", meterMessageStart)
		m.observe("", `{"type":"message_delta","usage":{"output_tokens":0}}`)
		m.observe("", "[DONE]")
		require.False(t, m.snapshot().Final)
		m.observe("", `{"type":"message_stop"}`)
		require.True(t, m.snapshot().Final)
		require.Zero(t, m.snapshot().Usage.OutputTokens)
	})
	t.Run("explicit zero input and output", func(t *testing.T) {
		var m anthropicStreamMeter
		m.observe("", `{"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":0}}}`)
		require.True(t, m.snapshot().Any)
		require.False(t, m.snapshot().Final)
		m.observe("", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`)
		require.True(t, m.snapshot().Final)
	})
	for name, tc := range map[string]struct {
		frame string
		any   bool
	}{
		"no usage":     {`{"type":"message_start","message":{}}`, false},
		"initial only": {meterMessageStart, true},
		"cache zero":   {`{"type":"message_start","message":{"usage":{"cache_read_input_tokens":0}}}`, true},
		"input only":   {`{"type":"message_start","message":{"usage":{"input_tokens":0}}}`, true},
		"output only":  {`{"type":"message_delta","usage":{"output_tokens":0}}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			var m anthropicStreamMeter
			m.observe("", tc.frame)
			m.observe("", `{"type":"message_stop"}`)
			require.Equal(t, tc.any, m.snapshot().Any)
			require.False(t, m.snapshot().Invalid || m.snapshot().Final)
		})
	}
}

func TestAnthropicStreamMeterRejectsInvalidMeasurements(t *testing.T) {
	for _, bad := range []string{"-1", "1.0000000000000000001", `"16493"`, "null", "false", "2147483648", "18446744073709551616", "1e999999999", "NaN"} {
		t.Run(bad, func(t *testing.T) {
			var m anthropicStreamMeter
			m.observe("", meterMessageStart)
			m.observe("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":`+bad+`}}`)
			require.True(t, m.snapshot().Invalid)
			require.Equal(t, 1, m.snapshot().Usage.OutputTokens)
			m.observe("", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":8}}`)
			require.Equal(t, 8, m.snapshot().Usage.OutputTokens)
			require.False(t, m.snapshot().Final, "valid later measurement must not erase invalid evidence")
		})
	}
	for _, bad := range []string{
		`{"type":"message_delta","usage":{"input_tokens":-1,"output_tokens":2}}`,
		`{"type":"message_delta","usage":{"output_tokens":3,"output_tokens":2}}`,
		`{"type":"message_delta","usage":{"output_tokens":2},"usage":{"output_tokens":7}}`,
		`{"type":"message_delta","usage":{"cached_tokens":-1}}`,
		`{"type":"message_delta","usage":{"cache_creation":false}}`,
		`{"type":"message_delta","usage":{"cache_creation":{"ephemeral_5m_input_tokens":2147483647,"ephemeral_1h_input_tokens":1}}}`,
		`{"type":"message_delta","usage":{"cache_creation_input_tokens":-1}}`,
		`{"type":"message_delta","usage":5}`,
		`{"type":"message_delta","usage":`,
	} {
		var m anthropicStreamMeter
		m.observe("message_delta", bad)
		require.True(t, m.snapshot().Invalid, bad)
		require.False(t, m.snapshot().Final)
		require.Zero(t, m.snapshot().Usage.CacheCreationInputTokens)
	}
}

func TestAnthropicStreamMeterPreservesIndependentEvidence(t *testing.T) {
	for _, bad := range []string{
		`"output_tokens":100,"output_tokens":9`,
		`"cache_creation_input_tokens":10,"cache_creation":{"ephemeral_5m_input_tokens":20}`,
		`"cache_creation_input_tokens":10,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}`,
		`"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_1h_input_tokens":100}`,
	} {
		var m anthropicStreamMeter
		m.observe("", `{"type":"message_start","message":{"usage":{"input_tokens":2,`+bad+`}}}`)
		m.observe("", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":8}}`)
		got := m.snapshot()
		require.True(t, got.Invalid, bad)
		require.False(t, got.Final)
		require.Equal(t, 2, got.Usage.InputTokens)
		require.Equal(t, 8, got.Usage.OutputTokens)
	}
}

func TestAnthropicStreamMeterMatchesCompatibleCacheRules(t *testing.T) {
	var m anthropicStreamMeter
	var usage ClaudeUsage
	s := newMinimalGatewayService()
	for _, frame := range []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":100,"prompt_tokens":100,"cache_creation":{"ephemeral_5m_input_tokens":10},"cached_tokens":30}}}`,
		`{"type":"message_delta","usage":{"cache_creation":{"ephemeral_1h_input_tokens":5},"prompt_tokens_details":{"cached_tokens":25}}}`,
		`{"type":"message_delta","usage":{"prompt_cache_hit_tokens":12,"prompt_cache_miss_tokens":8,"output_tokens":19}}`,
		`{"type":"message_delta","usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":20},"delta":{"stop_reason":"end_turn"}}`,
	} {
		s.parseSSEUsage(frame, &usage)
		m.observe("", frame)
		require.Equal(t, usage, m.snapshot().Usage)
	}
	require.True(t, m.snapshot().Final)
	require.Equal(t, 8, m.snapshot().Usage.InputTokens)
	require.Equal(t, 15, m.snapshot().Usage.CacheCreationInputTokens)
	require.Equal(t, 12, m.snapshot().Usage.CacheReadInputTokens)
}

func TestAnthropicStreamMeterSkipsContentAndHeartbeat(t *testing.T) {
	var m anthropicStreamMeter
	m.observe("ping", `{"type":"ping","usage":{"input_tokens":55}}`)
	m.observe("content_block_delta", `{"type":"content_block_delta","delta":{"text":"fixture content"},"usage":{"output_tokens":9}}`)
	require.Equal(t, AnthropicStreamSnapshot{}, m.snapshot())
	raw, err := json.Marshal(m.snapshot())
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture content")
	require.Contains(t, string(raw), `"output_known":false`)
}

func TestAnthropicStreamMeterCompactionReplacement(t *testing.T) {
	var m anthropicStreamMeter
	m.observe("", meterMessageStart)
	m.observe("", `{"type":"message_delta","usage":{"input_tokens":7,"output_tokens":5,"iterations":[{"type":"compaction","input_tokens":12,"output_tokens":11}]}}`)
	before := m.snapshot()
	require.Equal(t, 16, before.Usage.OutputTokens)
	m.observe("", `{"type":"message_delta","usage":{"input_tokens":0,"output_tokens":0,"iterations":[{"type":"compaction","input_tokens":100,"output_tokens":3,"cache_creation_input_tokens":11,"cache_creation":{"ephemeral_5m_input_tokens":4,"ephemeral_1h_input_tokens":7}}]}}`)
	m.observe("", `{"type":"message_delta","usage":{"output_tokens":88}}`)
	m.observe("", `{"type":"message_stop"}`)
	got := m.snapshot()
	require.True(t, got.Final)
	require.Equal(t, 16, before.Usage.compactionBillingTotals().OutputTokens)
	require.Equal(t, 3, got.Usage.OutputTokens)
	require.Equal(t, UsageTokens{InputTokens: 100, OutputTokens: 3, CacheCreationTokens: 11, CacheCreation5mTokens: 4, CacheCreation1hTokens: 7}, got.Usage.compactionBillingTotals())
}
