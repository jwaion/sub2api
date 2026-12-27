//go:build unit

package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type openAISSEHeartbeatProbe struct {
	filter  openAISSEHeartbeatFilter
	passed  []string
	drained []bool
	beats   []string
	frames  [][]string
	blocked []int
}

func (p *openAISSEHeartbeatProbe) feed(lines ...string) {
	for _, line := range lines {
		p.filter.feed(line, true, func(raw string, drained bool) {
			p.passed = append(p.passed, raw)
			p.drained = append(p.drained, drained)
		}, func(kind string) {
			p.beats = append(p.beats, kind)
			p.frames = append(p.frames, append([]string(nil), p.filter.lines...))
		}, func() {
			p.blocked = append(p.blocked, len(p.passed))
		})
	}
}

func TestOpenAISSEHeartbeatFilterWaitsForBoundary(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		lines []string
	}{
		{"ping", []string{"event: ping", "data: {}"}},
		{"pong", []string{"event:pong", `data:{"timestamp":1700000012.25}`}},
		{"heartbeat", []string{`data: {"type":"heartbeat","sequence_number":0}`}},
		{"keepalive", []string{"event: keepalive", ": provider", `data: {"type":"keepalive","sequence_number":7,"timestamp":1700000012000}`}},
		{"ping", []string{": preamble", `data: {"type":"ping"}`, "event: ping", ": tail"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var p openAISSEHeartbeatProbe
			p.feed(tc.lines...)
			require.True(t, p.filter.pending())
			require.Empty(t, p.beats)
			require.Empty(t, p.passed)
			p.feed("")
			require.Equal(t, []string{tc.kind}, p.beats)
			require.Equal(t, [][]string{tc.lines}, p.frames)
			require.Empty(t, p.passed)
			require.Empty(t, p.blocked)
			require.Equal(t, openAISSEHeartbeatFilter{}, p.filter)
		})
	}
}

func TestOpenAISSEHeartbeatFilterRejectsDisguisedOutput(t *testing.T) {
	for name, lines := range map[string][]string{
		"delta":                  {"event: keepalive", `data: {"type":"response.output_text.delta","delta":"partial"}`},
		"text":                   {`data: {"type":"ping","text":"partial"}`},
		"tool":                   {"event: pong", `data: {"item":{"type":"function_call"}}`},
		"meter":                  {`data: {"type":"heartbeat","usage":{"input_tokens":1}}`},
		"null meter":             {`data: {"type":"keepalive","usage":null}`},
		"extra property":         {"event: ping", `data: {"vendor":false}`},
		"conflicting types":      {"event: ping", `data: {"type":"pong"}`},
		"conflicting header":     {`data: {"type":"ping"}`, "event: response.created"},
		"conflicting data":       {`data: {"type":"keepalive"}`, ": note", `data: {"delta":"preserved"}`},
		"duplicate header":       {"event: heartbeat", "event: heartbeat", "data: {}"},
		"duplicate data":         {"event: heartbeat", "data: {}", "data: {}"},
		"duplicate JSON":         {`data: {"type":"ping","type":"response.failed"}`},
		"escaped duplicate":      {`data: {"type":"ping","\u0074ype":"ping"}`},
		"reverse duplicate":      {`data: {"type":"response.created","type":"ping"}`},
		"unknown event":          {"event: vendor", `data: {"type":"ping"}`},
		"unknown field":          {"event: ping", "data: {}", "x-extra: 1"},
		"reconnect id":           {"id: 1", "event: ping", "data: {}"},
		"empty object":           {"data: {}"},
		"missing data":           {"event: keepalive"},
		"empty data":             {"event: heartbeat", "data:"},
		"null type":              {"event: ping", `data: {"type":null}`},
		"padded type":            {`data: {"type":" keepalive "}`},
		"padded header":          {"event: ping ", "data: {}"},
		"nested timestamp":       {"event: ping", `data: {"timestamp":{"delta":"partial"}}`},
		"string timestamp":       {`data: {"type":"pong","timestamp":"not a number"}`},
		"infinite timestamp":     {`data: {"type":"pong","timestamp":1e400}`},
		"fractional sequence":    {`data: {"type":"pong","sequence_number":0.1}`},
		"negative sequence":      {`data: {"type":"pong","sequence_number":-1}`},
		"malformed JSON":         {"event: ping", "data: { } trailing"},
		"multiline JSON ping":    {"data: {", `data: "type":"ping"}`},
		"two JSON objects":       {`data: {"type":"ping"}{"delta":"partial"}`},
		"carriage return":        {"event: ping", ": comment\rdata: injected", "data: {}"},
		"invalid UTF8":           {"event: ping", ": \xff", "data: {}"},
		"heartbeat after field":  {"event: heartbeat", "retry: 10", `data: {"type":"heartbeat"}`},
		"unexpected data marker": {"event: keepalive", "data: [DONE]"},
	} {
		t.Run(name, func(t *testing.T) {
			var p openAISSEHeartbeatProbe
			frame := append(lines, "")
			p.feed(frame...)
			require.Equal(t, []int{0}, p.blocked, "block replay before any candidate line reaches the client")
			require.Equal(t, frame, p.passed)
			require.Empty(t, p.beats)
			require.False(t, p.filter.pending())
			p.feed(`data: {"type":"ping"}`, "")
			require.Equal(t, []string{"ping"}, p.beats, "reset at the actual frame boundary")
		})
	}
}

func TestOpenAISSEHeartbeatFilterOrdinaryEvents(t *testing.T) {
	var p openAISSEHeartbeatProbe
	lines := []string{
		": keepalive", "", ":", "",
		"event: response.created", `data: {"type":"response.created","response":{"padding":"` + strings.Repeat("a", 20000) + `"}}`, "",
		"event: response.output_text.delta", `data: {"type":"response.output_text.delta","delta":"partial"}`, "",
		`data: {"type":"response.failed","response":{"status":"failed"}}`, "",
		"data: [DONE]", "",
	}
	for i, line := range lines {
		p.feed(line)
		if !strings.HasPrefix(line, ":") {
			require.Equal(t, lines[:i+1], p.passed)
			require.True(t, p.drained[len(p.drained)-1])
			require.False(t, p.filter.pending())
		}
	}
	require.Empty(t, p.blocked)
	require.Empty(t, p.beats)
}

func TestOpenAISSEHeartbeatFilterKnownOutputPrefix(t *testing.T) {
	var p openAISSEHeartbeatProbe
	const start = `data: {"type":"response.output_text.delta",`
	const end = `data: "delta":"immediate"}`
	p.feed(start)
	require.False(t, p.filter.pending())
	require.Equal(t, []string{start}, p.passed)
	p.feed(end, "")
	require.Equal(t, []string{start, end, ""}, p.passed)
	require.Equal(t, []int{0}, p.blocked)
	require.Empty(t, p.beats)
}

func TestOpenAISSEHeartbeatFilterMultilineLifecycle(t *testing.T) {
	for _, kind := range []string{"response.created", "response.queued", "response.in_progress", "response.metadata"} {
		t.Run(kind, func(t *testing.T) {
			var p openAISSEHeartbeatProbe
			p.feed("data: {", `data: "type": "`+kind+`",`, ": keepalive", `data: "response": {"id":"resp_1", "output": [], "usage":null}}`)
			require.True(t, p.filter.pending())
			require.Empty(t, p.passed)
			p.feed("")
			require.Equal(t, []string{`data: {"type":"` + kind + `","response":{"id":"resp_1","output":[],"usage":null}}`, ": keepalive", ""}, p.passed)
			require.Equal(t, []bool{false, false, true}, p.drained)
			require.Empty(t, p.blocked)
			require.Empty(t, p.beats)
			require.False(t, p.filter.pending())
		})
	}
	var p openAISSEHeartbeatProbe
	p.feed("event: response.created", `data: {"response":`, `data: {"id":"resp_2"}}`, "")
	require.Equal(t, []string{"event: response.created", `data: {"response":{"id":"resp_2"}}`, ""}, p.passed)
	require.Empty(t, p.blocked)
}

func TestOpenAISSEHeartbeatFilterMultilineUnsafe(t *testing.T) {
	for _, tail := range []string{
		`"type":"response.output_text.delta","delta":"partial"}`,
		`"type":"response.created","delta":"partial"}`,
		`"type":"response.metadata","response":{"output_text":"partial"}}`,
		`"type":"response.created","response":{"output":[{"type":"function_call"}]}}`,
		`"type":"response.queued","response":{"usage":{"output_tokens":1}}}`,
		`"type":"response.created","response":{"usage":{"output_tokens":4},"usage":null}}`,
		`"type":"response.in_progress","tool_calls":[{}]}`,
		`"type":"response.failed","response":{"status":"failed"}}`,
		`"type":"response.metadata","type":"ping"}`,
		`"type":"response.created"} trailing`,
		`"type":"response.created"`,
	} {
		var p openAISSEHeartbeatProbe
		lines := []string{"data: {", "data: " + tail, ""}
		p.feed(lines...)
		require.Equal(t, []int{0}, p.blocked, tail)
		require.Equal(t, lines, p.passed)
		require.Empty(t, p.beats)
	}
}

func TestOpenAISSEHeartbeatFilterLimits(t *testing.T) {
	const ping = `data: {"type":"ping"}`
	for _, tc := range []struct {
		name, first, last  string
		maxBytes, maxLines int
	}{
		{"heartbeat", "event: ping", ping, openAISSEHeartbeatMaxBytes, openAISSEHeartbeatMaxLines},
		{"initial", "data: {", `data: "type":"response.created"}`, openAISSEInitialMaxBytes, openAISSEInitialMaxLines},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, extra := range []int{0, 1} {
				pad := strings.Repeat(" ", tc.maxBytes-len(tc.first)-len(tc.last)-2+extra)
				for _, lines := range [][]string{
					{tc.first, tc.last + pad},
					append(append([]string{tc.first}, strings.Fields(strings.Repeat(": ", tc.maxLines-2+extra))...), tc.last),
				} {
					var p openAISSEHeartbeatProbe
					p.feed(lines...)
					if extra == 0 {
						require.True(t, p.filter.pending())
						p.feed("")
						require.Empty(t, p.blocked)
						if tc.name == "heartbeat" {
							require.Equal(t, []string{"ping"}, p.beats)
						} else {
							require.NotEmpty(t, p.passed)
						}
					} else {
						require.Equal(t, []int{0}, p.blocked, "release overflow immediately without waiting for a separator")
						require.False(t, p.filter.pending())
						require.Empty(t, p.filter.lines)
						require.Equal(t, lines, p.passed)
						p.feed("")
						require.Empty(t, p.beats)
					}
				}
			}
		})
	}
}
