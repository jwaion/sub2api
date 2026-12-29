//go:build unit

package handler

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func newNativeGeminiPassthroughFixture(t *testing.T, stream bool) *gatewayGeminiEnvelopeFixture {
	t.Helper()
	f := newGatewayGeminiEnvelopeFixture(t, stream, false)
	f.account.Platform, f.account.Type = service.PlatformGemini, service.AccountTypeAPIKey
	// Use a built-in price and an alias target to check settlement against the actual model.
	f.c.Request.URL.Path = strings.Replace(f.c.Request.URL.Path, "gemini-2.5-flash", "gemini-3.6-flash", 1)
	f.c.Params[0].Value = strings.Replace(f.c.Params[0].Value, "gemini-2.5-flash", "gemini-3.6-flash", 1)
	f.account.Credentials["model_mapping"] = map[string]any{"gemini-3.6-flash": "wire-gemini"}
	f.account.Extra = map[string]any{"gemini_passthrough": true}
	f.account.Credentials["base_url"] = strings.TrimSuffix(f.account.GetCredential("base_url"), "/tenant/v1")
	f.scheduler.accounts = []*service.Account{f.account}
	return f
}

func TestGeminiNativePassthrough(t *testing.T) {
	const body = " { \"contents\":[{\"role\":\"user\",\"parts\":[{\"text\":\"hello\"}]}," +
		`{"role":"model","parts":[{"thoughtSignature":"original","functionCall":{"name":"foo"}},{"functionCall":{"name":"bar"}}]},{"parts":[]}], "custom":1.00 }` + "\n"
	const usage = `"usageMetadata":{"promptTokenCount":15,"cachedContentTokenCount":3,"candidatesTokenCount":9,"thoughtsTokenCount":4}`
	for _, tc := range []struct {
		name, contentType, response string
		stream, compressed          bool
	}{
		{"json", "application/json", " { " + usage + " }\n", false, false},
		{"gzip", "application/json", " { " + usage + " }\n", false, true},
		{"sse_single_newlines", "text/event-stream", "data: {}\ndata: {" + usage + "}\ndata: [DONE]\n", true, false},
		{"sse", "text/event-stream", ": comment\r\nid: keep\r\ndata: {\"usageMetadata\":{\"promptTokenCount\":15}}\r\n\r\nevent: custom\r\ndata: {\r\ndata: " + usage + "}\r\n\r\ndata: [DONE]", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newNativeGeminiPassthroughFixture(t, tc.stream)
			wire := []byte(body)
			if tc.compressed {
				var b bytes.Buffer
				w := gzip.NewWriter(&b)
				_, err := w.Write(wire)
				require.NoError(t, err)
				require.NoError(t, w.Close())
				wire = b.Bytes()
				f.c.Request.Header.Set("Content-Encoding", "gzip")
			}
			var sent atomic.Pointer[http.Request]
			var received atomic.Pointer[[]byte]
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				f.peerCalls.Add(1)
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				received.Store(&b)
				sent.Store(r)
				w.Header().Set("Content-Type", tc.contentType)
				w.Header().Set("Set-Cookie", "secret=test")
				w.Header().Set("X-Request-Id", "gemini-test-id")
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, tc.response)
			}))
			defer peer.Close()
			f.account.Credentials["base_url"] = peer.URL + "/tenant"
			req := f.c.Request
			req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(wire)), int64(len(wire))
			req.URL.RawQuery = "key=client&custom=a&custom=b"
			req.Header["X-My-Feature"] = []string{"alpha", "beta"}
			req.Header.Set("X-Goog-Api-Client", "client-version")
			req.Header.Set("Connection", "keep-alive, X-Private")
			for _, name := range []string{"X-Private", "X-Forwarded-For", "Cookie", "Authorization", "X-Api-Key", "X-Goog-Api-Key"} {
				req.Header.Set(name, "client")
			}
			f.handler.GeminiV1BetaModels(f.c)
			require.Equal(t, int32(1), f.peerCalls.Load(), f.rec.Body.String())
			up := sent.Load()
			require.NotNil(t, up)
			require.Equal(t, wire, *received.Load())
			require.Equal(t, "/tenant"+req.URL.Path, up.URL.Path)
			require.Equal(t, []string{"a", "b"}, up.URL.Query()["custom"])
			require.False(t, up.URL.Query().Has("key"))
			require.Equal(t, "synthetic-gateway-key", up.Header.Get("X-Goog-Api-Key"))
			require.Equal(t, []string{"alpha", "beta"}, up.Header.Values("X-My-Feature"))
			require.Equal(t, "client-version", up.Header.Get("X-Goog-Api-Client"))
			for _, name := range []string{"X-Private", "X-Forwarded-For", "Cookie", "Authorization", "X-Api-Key"} {
				require.Empty(t, up.Header.Get(name), name)
			}
			if tc.compressed {
				require.Equal(t, "gzip", up.Header.Get("Content-Encoding"))
			}
			if tc.stream {
				require.Equal(t, "sse", up.URL.Query().Get("alt"))
			}
			require.Equal(t, http.StatusCreated, f.rec.Code)
			require.Equal(t, tc.response, f.rec.Body.String())
			require.Empty(t, f.rec.Header().Get("Set-Cookie"))
			require.Equal(t, tc.contentType, f.rec.Header().Get("Content-Type"))
			require.Zero(t, f.slots.active)
			f.billing.mu.Lock()
			defer f.billing.mu.Unlock()
			require.Len(t, f.billing.commands, 1)
			bill := f.billing.commands[0]
			require.Equal(t, 12, bill.InputTokens)
			require.Equal(t, 13, bill.OutputTokens)
			require.Equal(t, 3, bill.CacheReadTokens)
			require.Positive(t, bill.BalanceCost)
		})
	}
}

func TestGeminiNativePassthroughError(t *testing.T) {
	f := newNativeGeminiPassthroughFixture(t, true)
	f.peerCode = http.StatusServiceUnavailable
	f.peerBody = " { \"usageMetadata\":{\"promptTokenCount\":5,\"candidatesTokenCount\":8},\"error\":\"test\" }\n"
	f.handler.GeminiV1BetaModels(f.c)
	require.Equal(t, int32(1), f.peerCalls.Load())
	require.Equal(t, f.peerCode, f.rec.Code)
	require.Equal(t, f.peerBody, f.rec.Body.String())
	f.assertReleasedWithoutBilling(t)
}

func TestGeminiNativePassthroughOpaqueResponse(t *testing.T) {
	f := newNativeGeminiPassthroughFixture(t, false)
	f.handler.cfg.Gateway.UpstreamResponseReadMaxBytes = 12
	f.peerBody = strings.Repeat("opaque response\n", 300)
	f.handler.GeminiV1BetaModels(f.c)
	require.Equal(t, int32(1), f.peerCalls.Load())
	require.Equal(t, http.StatusOK, f.rec.Code)
	require.Equal(t, f.peerBody, f.rec.Body.String())
	f.assertReleasedWithoutBilling(t)
}
