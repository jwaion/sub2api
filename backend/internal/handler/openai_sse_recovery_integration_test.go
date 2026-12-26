//go:build unit

package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// The local provider rejects the fixture ciphertext every time it sees it.
// A second handler shares only Redis, so a next-turn success in one attempt
// also verifies that the filtered input survived a gateway restart.
func TestOpenAISSERecoveryHandler(t *testing.T) {
	const (
		first     = `{"type":"reasoning","encrypted_content":"fixture-stale-A","summary":[{"type":"summary_text","text":"first readable summary"}]}`
		second    = `{"type":"reasoning","encrypted_content":"fixture-stale-B","summary":[{"type":"summary_text","text":"second readable summary"}]}`
		call      = `{"type":"function_call","name":"update_ledger","call_id":"fc_ledger_once","arguments":"{\"add\":7}"}`
		result    = `{"type":"function_call_output","call_id":"fc_ledger_once","output":"balance 18; applied once"}`
		task      = `{"role":"user","content":"Report the existing balance"}`
		failed    = `{"type":"response.failed","response":{"id":"resp_rejected","status":"failed","error":{"code":"invalid_encrypted_content","type":"invalid_request_error","message":"The encrypted content could not be verified."}}}`
		completed = `{"type":"response.completed","response":{"id":"resp_accepted","status":"completed","model":"gpt-5.1","error":null,"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"The balance is 18."}]}],"usage":{"input_tokens":5,"output_tokens":3}}}`
	)
	for _, tc := range []struct {
		name                          string
		settings                      map[string]string
		disableAfterOutput, realRedis bool
		multiple, partial, recovered  bool
	}{
		{name: "precise by default", recovered: true},
		{name: "master off", settings: map[string]string{service.SettingKeyOpenAISSERecoveryEnabled: "false"}},
		{name: "precise off", settings: map[string]string{service.SettingKeyOpenAISSERecoveryPreciseEnabled: "false"}},
		{name: "lossy off by default", multiple: true},
		{name: "lossy opt in", multiple: true, recovered: true, settings: map[string]string{service.SettingKeyOpenAISSERecoveryLossyEnabled: "true"}},
		{name: "master overrides lossy", multiple: true, settings: map[string]string{service.SettingKeyOpenAISSERecoveryEnabled: "false", service.SettingKeyOpenAISSERecoveryLossyEnabled: "true"}},
		{name: "recover after output on next node", partial: true, recovered: true},
		{name: "restart with isolated Redis", partial: true, recovered: true, realRedis: true},
		{name: "next turn off", partial: true, settings: map[string]string{service.SettingKeyOpenAISSERecoveryNextTurnEnabled: "false"}},
		{name: "master off ignores cached rejection", partial: true, disableAfterOutput: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var newClient func() *redis.Client
			if tc.realRedis {
				newClient = issue805Redis(t)
			} else {
				mr := miniredis.RunT(t)
				newClient = func() *redis.Client {
					client := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
					t.Cleanup(func() { _ = client.Close() })
					return client
				}
			}
			var mu sync.Mutex
			var sent [][]byte
			var identities []string
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				mu.Lock()
				sent = append(sent, body)
				identities = append(identities, r.Header.Get("Authorization"))
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				if strings.Contains(string(body), "fixture-stale-") {
					_, _ = io.WriteString(w, "data: "+`{"type":"response.created","response":{"id":"resp_rejected"}}`+"\n\n")
					if tc.partial {
						_, _ = io.WriteString(w, "data: "+`{"type":"response.output_text.delta","delta":"partial answer"}`+"\n\n")
					}
					_, _ = io.WriteString(w, "event: response.failed\ndata: "+failed+"\n\n")
					return
				}
				_, _ = io.WriteString(w, "event: response.completed\ndata: "+completed+"\n\ndata: [DONE]\n\n")
			}))
			defer provider.Close()
			usage := &readable409UsageRepo{}
			request := func(input string) string {
				t.Helper()
				cfg := &config.Config{RunMode: config.RunModeSimple}
				cfg.Security.URLAllowlist.AllowInsecureHTTP = true
				settings := service.NewSettingService(&contentModerationHandlerSettingRepo{values: tc.settings}, cfg)
				client := newClient()
				accounts := issue715AccountsOfType(service.AccountTypeAPIKey)
				for i := range accounts {
					accounts[i].Credentials["base_url"] = provider.URL
				}
				h := newOpenAIResponsesFailoverTestHandlerWithUsage(t, testutil.NewRealHTTPUpstream(cfg), repository.NewGatewayCache(client), settings, usage, accounts...)
				h.cfg.Security.URLAllowlist.AllowInsecureHTTP = true
				c, rec := newIssue715Context(t, `{"model":"gpt-5.1","stream":true,"store":false,"input":[`+input+`]}`)
				c.Request.Header.Set("session_id", "fixture-sse-recovery")
				key, ok := c.MustGet(string(middleware.ContextKeyAPIKey)).(*service.APIKey)
				require.True(t, ok)
				key.UserID = key.User.ID
				h.Responses(c)
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				return rec.Body.String()
			}
			history := first
			if tc.multiple {
				history += "," + second
			}
			input := strings.Join([]string{history, call, result, task}, ",")
			answer := request(input)
			if tc.partial {
				require.Contains(t, answer, "partial answer")
				require.Contains(t, answer, "invalid_encrypted_content")
				require.NotContains(t, answer, "response.completed")
				require.Empty(t, usage.snapshot())
				mu.Lock()
				calls := len(sent)
				mu.Unlock()
				require.Equal(t, 1, calls, "no automatic replay after delivery")
				if tc.disableAfterOutput {
					tc.settings = map[string]string{service.SettingKeyOpenAISSERecoveryEnabled: "false"}
				}
				answer = request(input + `,{"role":"user","content":"Continue"}`)
			}
			mu.Lock()
			defer mu.Unlock()
			require.NotEmpty(t, sent, answer)
			require.Contains(t, string(sent[0]), "fixture-stale-A")
			if !tc.recovered {
				want := 1
				if tc.partial {
					want = 2
				}
				require.Len(t, sent, want)
				require.Contains(t, string(sent[want-1]), "fixture-stale-A")
				require.Contains(t, answer, "invalid_encrypted_content")
				require.NotContains(t, answer, "response.completed")
				require.Empty(t, usage.snapshot())
				return
			}
			require.Len(t, sent, 2, answer)
			require.NotEmpty(t, identities[0])
			require.Equal(t, identities[0], identities[1])
			require.NotContains(t, answer, "resp_rejected")
			require.NotContains(t, answer, "invalid_encrypted_content")
			issue758CompletedResponse(t, answer, true)
			require.NotContains(t, string(sent[1]), "fixture-stale-")
			require.Contains(t, string(sent[1]), "first readable summary")
			if tc.multiple {
				require.Contains(t, string(sent[1]), "second readable summary")
			}
			require.Contains(t, string(sent[1]), "Report the existing balance")
			if tc.partial {
				require.Contains(t, string(sent[1]), "Continue")
			}
			require.JSONEq(t, call, gjson.GetBytes(sent[1], `input.#(type=="function_call")`).Raw)
			require.JSONEq(t, result, gjson.GetBytes(sent[1], `input.#(type=="function_call_output")`).Raw)
			require.Equal(t, 2, strings.Count(string(sent[1]), "fc_ledger_once"))
			rows := usage.snapshot()
			require.Len(t, rows, 1, "only the completed response contributes usage")
			require.Equal(t, 5, rows[0].InputTokens)
			require.Equal(t, 3, rows[0].OutputTokens)
		})
	}
}
