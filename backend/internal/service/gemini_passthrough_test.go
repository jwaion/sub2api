//go:build unit

package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestGeminiPassthroughScope(t *testing.T) {
	account := geminiSignalTestAccount()
	require.False(t, account.IsGeminiAPIKeyPassthroughEnabled())
	account.Extra = map[string]any{GeminiPassthroughExtraKey: "true"}
	require.False(t, account.IsGeminiAPIKeyPassthroughEnabled())
	account.Extra[GeminiPassthroughExtraKey] = true
	require.True(t, account.IsGeminiAPIKeyPassthroughEnabled())
	require.False(t, GeminiNativeAllowsDummyThoughtSignature(account, "gemini-3.6-flash", nil))
	for _, kind := range []string{AccountTypeOAuth, AccountTypeServiceAccount} {
		other := *account
		other.Type = kind
		require.False(t, other.IsGeminiAPIKeyPassthroughEnabled())
	}
	other := *account
	other.Platform = PlatformAnthropic
	require.False(t, other.IsGeminiAPIKeyPassthroughEnabled())
	account.Credentials["api_protocol"] = APIProtocolAdaptive
	require.False(t, account.IsGeminiAPIKeyPassthroughEnabled())
	require.False(t, account.geminiNativeTransportView().IsGeminiAPIKeyPassthroughEnabled())
}

func TestGeminiPassthroughInteractions(t *testing.T) {
	const terminal = `{"id":"test-id","status":"completed","usage":{"total_input_tokens":21,"total_output_tokens":7}}`
	for _, stream := range []bool{false, true} {
		body := []byte(`{ "model":"models/gemini-test", "input":"hello" }`)
		reply, contentType := " "+terminal+"\n", "application/json"
		if stream {
			body = []byte(`{ "model":"models/gemini-test", "stream":true, "input":"hello" }`)
			reply, contentType = ": ping\r\ndata: {\"event_type\":\"interaction.completed\",\"interaction\":"+terminal+"}\r\n\r\n", "text/event-stream"
		}
		c, rec := newGeminiNativeTestContext(t)
		c.Request.URL.Path = "/v1beta/interactions"
		c.Request.Header.Set("X-Vendor-Option", "custom")
		stub := &interactionsHTTPStub{resp: &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(reply)),
		}}
		svc := &GeminiMessagesCompatService{cfg: &config.Config{}, httpUpstream: stub}
		account := geminiSignalTestAccount()
		account.Credentials["model_mapping"] = map[string]any{"gemini-test": "alias"}
		account.Extra = map[string]any{GeminiPassthroughExtraKey: true}
		result, id, err := svc.ForwardInteractions(context.Background(), c, account, "gemini-test", stream, body)
		require.NoError(t, err)
		require.Equal(t, 1, stub.calls)
		require.Equal(t, "custom", stub.lastReq.Header.Get("X-Vendor-Option"))
		require.Equal(t, body, stub.lastBody)
		require.Equal(t, reply, rec.Body.String())
		require.Equal(t, "test-id", id)
		require.Equal(t, 21, result.Usage.InputTokens)
		require.Equal(t, 7, result.Usage.OutputTokens)
	}
}

func TestGeminiPassthroughCountTokensAndGzip(t *testing.T) {
	const reply = `{ "totalTokens" : 11 }`
	var b bytes.Buffer
	writer := gzip.NewWriter(&b)
	_, err := io.WriteString(writer, reply)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	for _, enabled := range []bool{false, true} {
		c, rec := newGeminiNativeTestContext(t)
		c.Request.Header.Set("X-Vendor-Option", "custom")
		stub := &interactionsHTTPStub{resp: &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(reply)),
		}}
		if enabled {
			stub.resp.Header.Set("Content-Encoding", "gzip")
			stub.resp.Body = io.NopCloser(bytes.NewReader(b.Bytes()))
		}
		svc := &GeminiMessagesCompatService{cfg: &config.Config{}, httpUpstream: stub}
		account := geminiSignalTestAccount()
		account.Credentials["model_mapping"] = map[string]any{"gemini-test": "alias"}
		if enabled {
			account.Extra = map[string]any{GeminiPassthroughExtraKey: true}
		}
		body := []byte(`{"contents":[{"parts":[]},{"parts":[{"text":"test"}]}]}`)
		result, err := svc.ForwardNative(context.Background(), c, account, "gemini-test", "countTokens", false, body)
		require.NoError(t, err)
		require.Equal(t, 1, stub.calls)
		require.Zero(t, result.Usage.InputTokens)
		if enabled {
			require.Equal(t, "/v1beta/models/gemini-test:countTokens", stub.lastReq.URL.Path)
			require.Equal(t, "custom", stub.lastReq.Header.Get("X-Vendor-Option"))
			require.Equal(t, body, stub.lastBody)
			require.Equal(t, b.Bytes(), rec.Body.Bytes())
			require.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))
			require.True(t, HTTPUpstreamRedirectsDisabled(stub.lastReq.Context()))
			require.Nil(t, stub.lastReq.GetBody)
		} else {
			require.Equal(t, "/v1beta/models/alias:countTokens", stub.lastReq.URL.Path)
			require.Empty(t, stub.lastReq.Header.Get("X-Vendor-Option"))
			require.NotContains(t, string(stub.lastBody), `"parts":[]`)
		}
	}
}
