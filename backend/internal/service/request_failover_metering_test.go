//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFirstOutputPreservesMeteredOpening(t *testing.T) {
	const failed = "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n\n"
	for _, opening := range []string{
		`{"type":"message_start","message":{"usage":{"input_tokens":8}}}`,
		`{"type":"message_start","message":{"usage":{"cache_read_input_tokens":42}}}`,
		`{"type":"response.created","response":{"usage":{"input_tokens":3}}}`,
		`{"choices":[{"delta":{"role":"assistant"}}],"usage":{"prompt_tokens":9}}`,
	} {
		require.False(t, streamEventHasOutput([]byte(opening)), "the normal first-output timer still applies")
		stream := "data: " + opening + "\n\n" + failed
		body := &firstOutputBody{source: io.NopCloser(strings.NewReader(stream))}
		body.waitForOutput()
		got, err := io.ReadAll(body)
		require.NoError(t, err)
		require.Equal(t, stream, string(got), "the stream handler needs the original meter")
	}
}

func TestFirstOutputPreservesAnthropicDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		account := relayTestAccount(1, "https://relay.example")
		account.Platform = PlatformAnthropic
		pool := &failoverPool{accounts: []Account{*account}}
		state := enabledTestFailover()
		selection, _, err := state.choose(t.Context(), pool.choice(nil))
		require.NoError(t, err)
		client, disconnect := context.WithCancel(WithRequestFailover(t.Context(), state))
		defer disconnect()
		drain := (&GatewayService{}).newAnthropicDrain(client, client, account.ID, 180*time.Second)
		defer drain.close()
		values := context.WithValue(client, anthropicDrainKey{}, drain)
		wire := apiKeyUpstreamContext{Context: drain.upstream, values: context.WithoutCancel(values)}
		req := generationRequest(t, wire, "/v1/messages", `{"model":"claude-sonnet-4","stream":true}`, nil)
		const final = "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":7}}\n\n"
		resp, err := sendWithFailover(req, selection.Account, func(req *http.Request) (*http.Response, error) {
			disconnect()
			return scriptedStream(req, io.EOF, scriptedChunk{45 * time.Second, final}), nil
		})
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		got, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, final, string(got))
	})
}
