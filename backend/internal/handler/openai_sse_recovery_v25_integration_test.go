//go:build unit

package handler

import (
	"fmt"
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

const (
	sseV25Task      = `{"type":"message","role":"user","content":"Report the total"}`
	sseV25Summary   = `"summary":[{"type":"summary_text","text":"The total was 18."}]`
	sseV25History   = `{"type":"reasoning","encrypted_content":"fixture-opaque",` + sseV25Summary + `},` + sseV25Task
	sseV25Filtered  = `{"type":"reasoning",` + sseV25Summary + `},` + sseV25Task
	sseV25Ping      = "event: ping\ndata: " + `{"type":"ping"}` + "\n\n"
	sseV25Text      = "data: " + `{"type":"response.output_text.delta","delta":"visible answer"}` + "\n\n"
	sseV25Redacted  = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_rejected","status":"failed","error":{"type":"invalid_request_error","code":"invalid_encrypted_content","upstream_code":"invalid_encrypted_content","status":400,"status_code":400,"message":"Upstream encrypted content error (details redacted)"}}}` + "\n\n"
	sseV25Admission = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_rejected","status":"failed","error":{"type":"admission_unavailable","code":"upstream_http_503","status":503,"status_code":503,"message":"Account eligibility changed; please retry with complete context"}}}` + "\n\n"
	sseV25Completed = "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_accepted","status":"completed","model":"gpt-5.1","error":null,"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"18"}]}],"usage":{"input_tokens":5,"output_tokens":3}}}` + "\n\ndata: [DONE]\n\n"
)

type sseV25Attempt struct {
	auth, body string
}

type sseV25Turn struct {
	answer string
	sent   []sseV25Attempt
	usage  []service.UsageLog
}

// The provider rejects the first N physical sends, flushing a ping before
// each failure. Every subsequent send succeeds, exposing any extra replay.
// Separate handler instances share only the provider and Redis across turns.
func newSSEV25Request(t *testing.T, values map[string]string, failures ...string) func(input, session string) sseV25Turn {
	t.Helper()
	mr := miniredis.RunT(t)
	var mu sync.Mutex
	var sent []sseV25Attempt
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		index := len(sent)
		sent = append(sent, sseV25Attempt{r.Header.Get("Authorization"), string(body)})
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if index < len(failures) {
			_, _ = io.WriteString(w, sseV25Ping)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			_, _ = io.WriteString(w, failures[index])
			return
		}
		_, _ = io.WriteString(w, sseV25Completed)
	}))
	t.Cleanup(provider.Close)
	return func(input, session string) sseV25Turn {
		t.Helper()
		cfg := &config.Config{RunMode: config.RunModeSimple}
		cfg.Security.URLAllowlist.AllowInsecureHTTP = true
		settings := service.NewSettingService(&contentModerationHandlerSettingRepo{values: values}, cfg)
		client := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
		t.Cleanup(func() { _ = client.Close() })
		usage := &readable409UsageRepo{}
		accounts := issue715AccountsOfType(service.AccountTypeAPIKey)
		// Keep an unused third account available when checking the retry cap.
		third := accounts[1]
		third.ID, third.Priority = 3, 2
		third.Credentials = map[string]any{"api_key": "fixture-key-3"}
		accounts = append(accounts, third)
		for i := range accounts {
			accounts[i].Credentials["base_url"] = provider.URL
		}
		h := newOpenAIResponsesFailoverTestHandlerWithUsage(t, testutil.NewRealHTTPUpstream(cfg), repository.NewGatewayCache(client), settings, usage, accounts...)
		h.cfg.Security.URLAllowlist.AllowInsecureHTTP = true
		c, rec := newIssue715Context(t, `{"model":"gpt-5.1","stream":true,"store":false,"input":[`+input+`]}`)
		if session != "" {
			c.Request.Header.Set("session_id", session)
		}
		key, ok := c.MustGet(string(middleware.ContextKeyAPIKey)).(*service.APIKey)
		require.True(t, ok)
		key.UserID = key.User.ID

		mu.Lock()
		start := len(sent)
		mu.Unlock()
		h.Responses(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		mu.Lock()
		defer mu.Unlock()
		return sseV25Turn{rec.Body.String(), append([]sseV25Attempt(nil), sent[start:]...), usage.snapshot()}
	}
}

func (turn sseV25Turn) check(t *testing.T, attempts int, failureCode string) {
	t.Helper()
	require.Len(t, turn.sent, attempts, turn.answer)
	for _, attempt := range turn.sent {
		require.NotEmpty(t, attempt.auth)
	}
	if failureCode != "" {
		var codes []string
		for _, line := range strings.Split(turn.answer, "\n") {
			if data, ok := strings.CutPrefix(line, "data:"); ok && gjson.Get(data, "type").String() == "response.failed" {
				codes = append(codes, gjson.Get(data, "response.error.code").String())
			}
		}
		require.Equal(t, []string{failureCode}, codes, turn.answer)
		require.NotContains(t, turn.answer, "response.completed")
		require.Empty(t, turn.usage)
		return
	}
	issue758CompletedResponse(t, turn.answer, true)
	require.NotContains(t, turn.answer, "response.failed")
	require.NotContains(t, turn.answer, "resp_rejected")
	require.Len(t, turn.usage, 1)
	require.Equal(t, 5, turn.usage[0].InputTokens)
	require.Equal(t, 3, turn.usage[0].OutputTokens)
	require.Equal(t, fmt.Sprintf("Bearer fixture-key-%d", turn.usage[0].AccountID), turn.sent[attempts-1].auth)
}

func TestOpenAISSERecoveryRedactedHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, disabled string
	}{
		{"single reasoning after ping", ""},
		{"redacted off", service.SettingKeyOpenAISSERecoveryRedactedEnabled},
		{"precise off", service.SettingKeyOpenAISSERecoveryPreciseEnabled},
		{"master off", service.SettingKeyOpenAISSERecoveryEnabled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := map[string]string{}
			if tc.disabled != "" {
				settings[tc.disabled] = "false"
			}
			request := newSSEV25Request(t, settings, sseV25Redacted)
			turn := request(sseV25History, "redacted-thread")
			if tc.disabled != "" {
				turn.check(t, 1, "invalid_encrypted_content")
			} else {
				turn.check(t, 2, "")
				require.Equal(t, turn.sent[0].auth, turn.sent[1].auth)
				require.JSONEq(t, "["+sseV25Filtered+"]", gjson.Get(turn.sent[1].body, "input").Raw)
			}
			require.JSONEq(t, "["+sseV25History+"]", gjson.Get(turn.sent[0].body, "input").Raw)
		})
	}
}

func TestOpenAISSERecoverySuspectNextTurnHTTP(t *testing.T) {
	const followUp = `,{"type":"message","role":"user","content":"Continue"}`
	for _, tc := range []struct {
		name, session string
		settings      map[string]string
		filter        bool
	}{
		{"same session once", "origin", map[string]string{service.SettingKeyOpenAISSERecoverySuspectEnabled: "true"}, true},
		{"default off", "origin", nil, false},
		{"other session", "other", map[string]string{service.SettingKeyOpenAISSERecoverySuspectEnabled: "true"}, false},
		{"next turn off", "origin", map[string]string{service.SettingKeyOpenAISSERecoverySuspectEnabled: "true", service.SettingKeyOpenAISSERecoveryNextTurnEnabled: "false"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := newSSEV25Request(t, tc.settings, sseV25Text+sseV25Redacted)
			first := request(sseV25History, "origin")
			first.check(t, 1, "invalid_encrypted_content")
			require.Contains(t, first.answer, "visible answer")
			require.JSONEq(t, "["+sseV25History+"]", gjson.Get(first.sent[0].body, "input").Raw)

			second := request(sseV25History+followUp, tc.session)
			second.check(t, 1, "")
			require.Equal(t, first.sent[0].auth, second.sent[0].auth)
			want := sseV25History
			if tc.filter {
				want = sseV25Filtered
			}
			require.JSONEq(t, "["+want+followUp+"]", gjson.Get(second.sent[0].body, "input").Raw)
			if tc.filter {
				third := request(sseV25History+followUp, tc.session)
				third.check(t, 1, "")
				require.Equal(t, first.sent[0].auth, third.sent[0].auth)
				require.JSONEq(t, "["+sseV25History+followUp+"]", gjson.Get(third.sent[0].body, "input").Raw)
			}
		})
	}
}

// API-key store=false strips rs_* IDs and references, and drops reasoning
// without ciphertext. These inputs therefore look identical at the provider.
func TestOpenAISSERecoveryRedactedOriginalHistoryHTTP(t *testing.T) {
	const (
		original     = `{"type":"reasoning","id":"rs_original","encrypted_content":"fixture-opaque",` + sseV25Summary + `},` + sseV25Task
		reference    = original + `,{"type":"item_reference","id":"rs_ref"}`
		newReasoning = original + `,{"type":"reasoning","summary":[{"type":"summary_text","text":"New reasoning"}]}`
		followUp     = `,{"type":"message","role":"user","content":"Continue"}`
		session      = "store-false-history"
	)
	settings := map[string]string{service.SettingKeyOpenAISSERecoverySuspectEnabled: "true"}
	for _, tc := range []struct{ name, input string }{
		{"provider reference", reference},
		{"new reasoning", newReasoning},
	} {
		t.Run(tc.name+" before output", func(t *testing.T) {
			request := newSSEV25Request(t, nil, sseV25Redacted)
			first := request(tc.input, session)
			first.check(t, 1, "invalid_encrypted_content")
			require.JSONEq(t, "["+sseV25History+"]", gjson.Get(first.sent[0].body, "input").Raw)
		})
		t.Run(tc.name+" cannot seed a later rewrite", func(t *testing.T) {
			request := newSSEV25Request(t, settings, sseV25Text+sseV25Redacted)
			first := request(tc.input, session)
			first.check(t, 1, "invalid_encrypted_content")
			require.Contains(t, first.answer, "visible answer")
			second := request(original, session)
			second.check(t, 1, "")
			require.Equal(t, first.sent[0].auth, second.sent[0].auth)
			for _, turn := range []sseV25Turn{first, second} {
				require.JSONEq(t, "["+sseV25History+"]", gjson.Get(turn.sent[0].body, "input").Raw)
			}
		})
	}

	t.Run("only the matching source can consume the record", func(t *testing.T) {
		request := newSSEV25Request(t, settings, sseV25Text+sseV25Redacted)
		first := request(original, session)
		first.check(t, 1, "invalid_encrypted_content")
		require.JSONEq(t, "["+sseV25History+"]", gjson.Get(first.sent[0].body, "input").Raw)
		for _, tc := range []struct{ name, input, want string }{
			{"changed ID", strings.Replace(original, "rs_original", "rs_changed", 1), sseV25History},
			{"missing ID", sseV25History, sseV25History},
			{"provider reference", reference, sseV25History},
			{"new reasoning", newReasoning, sseV25History},
			{"original plus follow-up", original + followUp, sseV25Filtered + followUp},
			{"already consumed", original + followUp, sseV25History + followUp},
		} {
			turn := request(tc.input, session)
			turn.check(t, 1, "")
			require.Equal(t, first.sent[0].auth, turn.sent[0].auth, tc.name)
			require.JSONEq(t, "["+tc.want+"]", gjson.Get(turn.sent[0].body, "input").Raw, tc.name)
		}
	})
}

func TestOpenAISSERecoveryAdmissionHTTP(t *testing.T) {
	const (
		metered = "data: " + `{"type":"response.in_progress","response":{"usage":{"input_tokens":7}}}` + "\n\n"
		tool    = "data: " + `{"type":"response.output_item.added","item":{"type":"function_call","call_id":"fc_once","name":"update_ledger","arguments":""}}` + "\n\n"
	)
	for _, tc := range []struct {
		name               string
		disabled           []string
		before             string
		failures, attempts int
		switchAccount      bool
	}{
		{name: "same then alternate", failures: 2, attempts: 3, switchAccount: true},
		{name: "same succeeds", failures: 1, attempts: 2},
		{name: "alternate also rejected", failures: 3, attempts: 3, switchAccount: true},
		{name: "same off", disabled: []string{service.SettingKeyOpenAIAdmissionRecoverySameAccountEnabled}, failures: 1, attempts: 2, switchAccount: true},
		{name: "alternate off", disabled: []string{service.SettingKeyOpenAIAdmissionRecoveryFailoverEnabled}, failures: 2, attempts: 2},
		{name: "both retries off", disabled: []string{service.SettingKeyOpenAIAdmissionRecoverySameAccountEnabled, service.SettingKeyOpenAIAdmissionRecoveryFailoverEnabled}, failures: 1, attempts: 1},
		{name: "admission off", disabled: []string{service.SettingKeyOpenAIAdmissionRecoveryEnabled}, failures: 1, attempts: 1},
		{name: "encrypted recovery off", disabled: []string{service.SettingKeyOpenAISSERecoveryEnabled}, failures: 2, attempts: 3, switchAccount: true},
		{name: "visible output", before: sseV25Text, failures: 1, attempts: 1},
		{name: "nonzero usage", before: metered, failures: 1, attempts: 1},
		{name: "tool announced", before: tool, failures: 1, attempts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := map[string]string{
				service.SettingKeyOpenAIAdmissionRecoveryEnabled: "true",
				service.SettingKeyOpenAIAdmissionRecoveryDelayMS: "0",
			}
			for _, k := range tc.disabled {
				settings[k] = "false"
			}
			failures := make([]string, tc.failures)
			for i := range failures {
				failures[i] = tc.before + sseV25Admission
			}
			request := newSSEV25Request(t, settings, failures...)
			turn := request(sseV25Task, "")
			code := ""
			if tc.attempts == tc.failures {
				code = "upstream_http_503"
			}
			turn.check(t, tc.attempts, code)
			if tc.before == sseV25Text {
				require.Contains(t, turn.answer, "visible answer")
			}
			first := turn.sent[0]
			require.JSONEq(t, "["+sseV25Task+"]", gjson.Get(first.body, "input").Raw)
			for i, sent := range turn.sent {
				require.JSONEq(t, first.body, sent.body, "admission recovery must keep the full request")
				if i == tc.attempts-1 && tc.switchAccount {
					require.NotEqual(t, first.auth, sent.auth)
				} else {
					require.Equal(t, first.auth, sent.auth)
				}
			}
		})
	}
}
