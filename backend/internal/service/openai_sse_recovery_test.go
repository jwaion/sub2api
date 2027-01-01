//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/mihomo"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func sseRecoveryProviderFailure(extra string) string {
	return encryptedSSERetryEvent(`{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content","message":"The encrypted content could not be verified."}` + extra + `}}`)
}

func TestOpenAISSERecoveryExecutionAndUsageGuards(t *testing.T) {
	for _, tc := range []struct {
		name, before, terminal, reason string
		recover                        bool
	}{
		{"no output", "", "", "", true},
		{"empty event", `{"type":"response.output_text.delta","delta":""}`, "", "", true},
		{"only queue", "queue", "", "", true},
		{"only keepalive", `{"type":"keepalive","sequence_number":9}`, "", "", true},
		{"mislabeled delta", "mislabeled", "", "output_started", false},
		{"empty metadata", `{"type":"response.in_progress","response":{"usage":null,"output":[]}}`, `,"usage":{"input_tokens":0,"output_tokens":0}`, "", true},
		{"pending tool", `{"type":"response.output_item.added","item":{"type":"function_call","name":"edit","call_id":"fc_1","arguments":""}}`, "", "execution_risk", false},
		{"text", `{"type":"response.output_text.delta","delta":"delivered"}`, "", "output_started", false},
		{"usage before error", `{"type":"response.in_progress","response":{"usage":{"input_tokens":5}}}`, "", "usage_observed", false},
		{"usage terminal", "", `,"usage":{"input_tokens":7,"output_tokens":0}`, "usage_observed", false},
		{"tool meter", "", `,"tool_usage":{"image_gen":{"output_tokens":7}}`, "usage_observed", false},
		{"search meter", "", `,"usage":{"server_tool_use":{"web_search_requests":1}}`, "usage_observed", false},
		{"ambiguous meter", "", `,"usage":{"input_tokens":"unknown"}`, "usage_observed", false},
		{"terminal output", "", `,"output":[{"type":"function_call","name":"edit","arguments":"{}"}]`, "execution_risk", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newStreamLineageTestContext("test-sse-execution")
			before := ""
			if tc.before == "queue" {
				c.Header("Content-Type", "text/event-stream")
				n, err := c.Writer.WriteString(":\n\n")
				require.NoError(t, err)
				c.Writer.Flush()
				RecordOpenAIQueueHeartbeat(c, n)
			} else if tc.before == "mislabeled" {
				before = "event: keepalive\n" + streamLineageDeltaEvent
			} else if tc.before != "" {
				before = encryptedSSERetryEvent(tc.before)
			}
			u := &httpUpstreamSequenceRecorder{responses: []*http.Response{newStreamLineageSSEResponse(before, sseRecoveryProviderFailure(tc.terminal)), newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent)}}
			s := newStreamLineageHTTPService(u)
			_, err := s.Forward(context.Background(), c, newStreamLineageHTTPAccount(), []byte(streamLineageTestBody))
			v, _ := c.Get(OpsUpstreamErrorsKey)
			events, ok := v.([]*OpsUpstreamErrorEvent)
			require.True(t, ok)
			require.NotEmpty(t, events)
			d := events[0].SSERecovery
			require.NotNil(t, d)
			if tc.recover {
				require.NoError(t, err)
				require.Equal(t, 2, u.callCount)
				require.Contains(t, rec.Body.String(), "partial")
				require.NotContains(t, rec.Body.String(), "invalid_encrypted_content")
				require.True(t, d.RetryScheduled)
				require.Equal(t, tc.before == "queue" || tc.name == "only keepalive", d.HeartbeatOnly)
			} else {
				require.Error(t, err)
				require.Equal(t, 1, u.callCount)
				require.False(t, d.RetryScheduled)
				require.Equal(t, tc.reason, d.Reason)
				require.NotContains(t, rec.Body.String(), "response.completed")
			}
			b, err := json.Marshal(d)
			require.NoError(t, err)
			require.NotContains(t, string(b), "gAAA-foreign")
		})
	}
}

func TestOpenAISSERecoveryCacheScopesForward(t *testing.T) {
	const targeted = `{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content","message":"The encrypted content gAAA...eign could not be verified. Reason: Encrypted content could not be decrypted or parsed."}}}`
	for _, tc := range []struct {
		name                         string
		generic, disableShare, match bool
	}{
		{"targeted", false, false, true}, {"generic", true, false, false}, {"cross disabled", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := encryptedSSERetryEvent(targeted)
			if tc.generic {
				failure = sseRecoveryProviderFailure("")
			}
			u := &httpUpstreamSequenceRecorder{responses: []*http.Response{newStreamLineageSSEResponse(streamLineageDeltaEvent, failure)}}
			s := newStreamLineageHTTPService(u)
			if tc.disableShare {
				s.settingService = NewSettingService(&history400SettingsRepo{values: map[string]string{SettingKeyOpenAISSERecoveryCrossThreadEnabled: "false"}}, s.cfg)
			}
			for i := 0; i < 7; i++ {
				if i > 0 {
					u.responses = append(u.responses, newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent))
				}
				session := "main"
				if i == 5 {
					session = "other"
				}
				c, _ := newStreamLineageTestContext(session)
				group := int64(35)
				k := &APIKey{ID: 2, UserID: 4, GroupID: &group, AllowLongContext: true}
				a := newStreamLineageHTTPAccount()
				a.GroupIDs = []int64{35, 36}
				switch i {
				case 1:
					k.UserID++
				case 2:
					group++
				case 3:
					a.Credentials["api_key"] = "other-token"
				case 4:
					a.Credentials["base_url"] = "https://api.example.org"
				}
				c.Set("api_key", k)
				_, err := s.Forward(context.Background(), c, a, []byte(streamLineageTestBody))
				if i == 0 {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
				require.Equal(t, i+1, u.callCount)
				removed := i == 6 || (i == 5 && tc.match)
				require.Equal(t, !removed, gjson.GetBytes(u.bodies[i], "input.0.encrypted_content").Exists(), "request %d", i)
			}
		})
	}
}

func TestOpenAISSERecoveryProvisionalErrorAndBudget(t *testing.T) {
	bare := encryptedSSERetryEvent(`{"type":"error","error":{"code":"invalid_encrypted_content","message":"rejected"}}`)
	for _, status := range []string{"cancelled", "canceled", "incomplete"} {
		t.Run("oauth "+status+" supersedes provisional error", func(t *testing.T) {
			terminal := "event: response." + status + "\n" + encryptedSSERetryEvent(`{"type":"response.`+status+`","response":{"status":"`+status+`"}}`)
			u := &httpUpstreamSequenceRecorder{responses: []*http.Response{newStreamLineageSSEResponse(bare, terminal), newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent)}}
			s := newStreamLineageHTTPService(u)
			a := newStreamLineageHTTPAccount()
			a.Type = AccountTypeOAuth
			a.Credentials["access_token"] = "fixture-token"
			c, rec := newStreamLineageTestContext(status)
			_, _ = s.Forward(t.Context(), c, a, []byte(streamLineageTestBody))
			require.Equal(t, 1, u.callCount)
			require.Contains(t, rec.Body.String(), "event: response."+status)
			require.NotContains(t, rec.Body.String(), "invalid_encrypted_content")
			c, _ = newStreamLineageTestContext(status)
			_, err := s.Forward(t.Context(), c, a, []byte(streamLineageTestBody))
			require.NoError(t, err)
			require.Contains(t, string(u.bodies[1]), "gAAA-foreign")
		})
	}
	t.Run("oauth success supersedes provisional error", func(t *testing.T) {
		u := &httpUpstreamSequenceRecorder{responses: []*http.Response{newStreamLineageSSEResponse(bare, streamLineageDoneEvent), newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent)}}
		s := newStreamLineageHTTPService(u)
		a := newStreamLineageHTTPAccount()
		a.Type = AccountTypeOAuth
		a.Credentials["access_token"] = "fixture-token"
		for i := 0; i < 2; i++ {
			c, rec := newStreamLineageTestContext("oauth-provisional")
			_, err := s.Forward(context.Background(), c, a, []byte(streamLineageTestBody))
			require.NoError(t, err)
			require.NotContains(t, rec.Body.String(), "invalid_encrypted_content")
			require.Equal(t, i+1, u.callCount)
			require.Contains(t, string(u.bodies[i]), "gAAA-foreign")
		}
	})
	t.Run("no third attempt after SSE then HTTP 400 beta", func(t *testing.T) {
		first := encryptedSSERetryEvent(strings.TrimSuffix(locatorFailure("AAAA...1111"), "}") + `,"type":"error"}`)
		second := newStreamLineageSSEResponse(history400Failure)
		second.StatusCode = 400
		second.Header.Set("Content-Type", "application/json")
		u := &httpUpstreamSequenceRecorder{responses: []*http.Response{newStreamLineageSSEResponse(first), second, newStreamLineageSSEResponse(streamLineageDoneEvent)}}
		s := newStreamLineageHTTPService(u)
		s.settingService = NewSettingService(&history400SettingsRepo{values: map[string]string{SettingKeyOpenAI400OmitEncryptedHistoryEnabled: "true", SettingKeyOpenAISSERecoveryNextTurnEnabled: "false"}}, s.cfg)
		a := newStreamLineageHTTPAccount()
		body := history400Body(history400Input, true)
		for i := 0; i < 2; i++ {
			c, _ := newStreamLineageTestContext("sse400")
			c.Set("api_key", &APIKey{ID: 11, AllowLongContext: true})
			ctx := s.WithOpenAIAgentMessageRecovery(context.Background(), c, body, "sse400", "gpt-5.1")
			c.Request = c.Request.WithContext(ctx)
			_, err := s.Forward(ctx, c, a, body)
			if i == 0 {
				require.Error(t, err)
				require.Equal(t, 2, u.callCount)
			} else {
				require.NoError(t, err)
				require.Contains(t, string(u.bodies[2]), "BBBB-fixture-2222")
			}
		}
	})
}

func TestOpenAISSERecoveryRequiresCompleteError(t *testing.T) {
	for name, first := range map[string]string{
		"incomplete":       "data: " + encryptedSSERetryFailure + "\n",
		"conflicting data": "data: " + encryptedSSERetryFailure + "\ndata: {\"type\":\"response.completed\"}\n\n",
		"wrong status":     encryptedSSERetryEvent(strings.Replace(encryptedSSERetryFailure, `"type":"response.failed"`, `"type":"response.failed","status":429`, 1)),
		"wrong error type": encryptedSSERetryEvent(strings.Replace(encryptedSSERetryFailure, `"code":`, `"type":"server_error","code":`, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			u := &httpUpstreamSequenceRecorder{responses: []*http.Response{newStreamLineageSSEResponse(first), newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent)}}
			s := newStreamLineageHTTPService(u)
			for i := 0; i < 2; i++ {
				c, _ := newStreamLineageTestContext("incomplete-frame")
				_, err := s.Forward(context.Background(), c, newStreamLineageHTTPAccount(), []byte(streamLineageTestBody))
				if i == 0 {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
				require.Equal(t, i+1, u.callCount)
				require.Contains(t, string(u.bodies[i]), "gAAA-foreign")
			}
		})
	}
}

func TestOpenAISSERecoveryKeepaliveThenHTTPFailure(t *testing.T) {
	second := newStreamLineageSSEResponse(history400Failure)
	second.StatusCode = 400
	second.Header.Set("Content-Type", "application/json")
	u := &httpUpstreamSequenceRecorder{responses: []*http.Response{
		newStreamLineageSSEResponse("event: keepalive\ndata: {\"type\":\"keepalive\"}\n\n", sseRecoveryProviderFailure("")), second,
	}}
	s := newStreamLineageHTTPService(u)
	c, rec := newStreamLineageTestContext("keepalive-400")
	defer WrapOpenAIResponsesHeaderWait(c, true)()
	_, err := s.Forward(context.Background(), c, newStreamLineageHTTPAccount(), []byte(streamLineageTestBody))
	require.Error(t, err)
	require.Equal(t, 2, u.callCount)
	require.Equal(t, 200, rec.Code)
	require.Contains(t, rec.Body.String(), "event: keepalive")
	require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed"))
	require.NotContains(t, rec.Body.String(), "\n{")
	require.NotContains(t, rec.Body.String(), "response.completed")
}

func TestOpenAISSERecoveryAgentAffinity(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		s := newStreamLineageHTTPService(nil)
		if !enabled {
			s.settingService = NewSettingService(&history400SettingsRepo{values: map[string]string{SettingKeyOpenAISSERecoveryEnabled: "false"}}, s.cfg)
		}
		c, _ := newStreamLineageTestContext("agent-affinity")
		c.Set("api_key", &APIKey{ID: 8, UserID: 18})
		body := []byte(`{"model":"gpt-5.1","stream":true,"input":[{"type":"agent_message","encrypted_content":"fixture-agent"}]}`)
		ctx := s.WithOpenAIAgentMessageRecovery(context.Background(), c, body, "agent-affinity", "gpt-5.1")
		require.Equal(t, enabled, ctx.Value(openAIEncryptedReasoningAffinityKey{}) == true)
		SetOpenAIClientTransport(c, OpenAIClientTransportWS)
		ctx = s.WithOpenAIAgentMessageRecovery(context.Background(), c, body, "agent-affinity", "gpt-5.1")
		require.NotEqual(t, true, ctx.Value(openAIEncryptedReasoningAffinityKey{}))
	}
}

func TestOpenAISSERecoveryRouteRecheck(t *testing.T) {
	s := newStreamLineageHTTPService(nil)
	c, _ := newStreamLineageTestContext("route-recheck")
	a := newStreamLineageHTTPAccount()
	body := []byte(streamLineageTestBody)
	r := s.newSSERecovery(t.Context(), c, a, body, true, false)
	require.NotNil(t, r)
	req, err := http.NewRequest("POST", "https://api.openai.example/v1/responses", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer synthetic-a")
	_, err = r.beforeSend(t.Context(), s, c, a, req, body, "gpt-5.1")
	require.NoError(t, err)
	r.retried = true
	req.Header.Set("Authorization", "Bearer synthetic-b")
	_, err = r.beforeSend(t.Context(), s, c, a, req, body, "gpt-5.1")
	require.Error(t, err)
	require.Equal(t, "route_changed", r.diagnostic.Reason)
}

func TestOpenAISSERecoverySelectedProxy(t *testing.T) {
	a := newStreamLineageHTTPAccount()
	req, err := http.NewRequest("POST", "https://api.openai.example/v1/responses", nil)
	require.NoError(t, err)
	route := func(id int64, model, project string) [32]byte {
		lease := &mihomo.BPSLease{ProxyID: id}
		proxy := &openAIRequestProxyRoute{accountID: a.ID, proxy: "http://localhost", lease: lease}
		r := req.Clone(context.WithValue(t.Context(), openAIRequestProxyContextKey{}, proxy))
		r.Header.Set("OpenAI-Project", project)
		return openAISSEAccountRoute(a, r, model)
	}
	first := route(1, "gpt-5.1", "a")
	require.Equal(t, first, route(1, "gpt-5.1", "a"))
	require.NotEqual(t, first, route(2, "gpt-5.1", "a"))
	require.NotEqual(t, first, route(1, "gpt-5.2", "a"))
	require.NotEqual(t, first, route(1, "gpt-5.1", "b"))
}

func TestOpenAISSERecoveryKeepsSoleInput(t *testing.T) {
	for _, item := range []string{
		`{"type":"reasoning","encrypted_content":"gAAA-only"}`,
		`{"type":"reasoning","id":"rs_only","summary":[],"encrypted_content":"gAAA-only"}`,
	} {
		s := newStreamLineageHTTPService(nil)
		c, _ := newStreamLineageTestContext("sole-input")
		a := newStreamLineageHTTPAccount()
		body := []byte(`{"stream":true,"input":[` + item + `]}`)
		req, err := http.NewRequest("POST", "https://api.openai.example/v1/responses", nil)
		require.NoError(t, err)
		ctx := t.Context()
		r := s.newSSERecovery(ctx, c, a, body, true, false)
		require.NotNil(t, r)
		_, err = r.beforeSend(ctx, s, c, a, req, body, "gpt-5.1")
		require.NoError(t, err)
		signal := &openAIEncryptedContentRecoverySignal{digest: openAIEncryptedContentDigest("gAAA-only")}
		require.True(t, r.remember(ctx, s, signal.digest, false))
		_, retry, ok := r.prepareRetry(ctx, s, c, a, body, signal, 1)
		require.False(t, ok)
		require.Equal(t, body, retry)
		next := s.newSSERecovery(ctx, c, a, body, true, false)
		filtered, err := next.beforeSend(ctx, s, c, a, req, body, "gpt-5.1")
		require.NoError(t, err)
		require.Nil(t, filtered)
	}
}

// Once a stream was retried for a precise rejection, a second rejection
// must terminate the request, even if it suggests an alternate effort.
func TestOpenAISSERecoveryEffortBudget(t *testing.T) {
	first := encryptedSSERetryEvent(strings.TrimSuffix(locatorFailure("AAAA...1111"), "}") + `,"type":"error"}`)
	second := newStreamLineageSSEResponse(`{"error":{"message":"Choose reasoning effort low, medium, high, xhigh or max for this model"}}`)
	second.StatusCode = 400
	second.Header.Set("Content-Type", "application/json")
	u := &httpUpstreamSequenceRecorder{responses: []*http.Response{newStreamLineageSSEResponse(first), second, newStreamLineageSSEResponse(streamLineageDoneEvent)}}
	s := newStreamLineageHTTPService(u)
	s.settingService = NewSettingService(&history400SettingsRepo{values: map[string]string{SettingKeyOpenAI400OmitEncryptedHistoryEnabled: "true", SettingKeyOpenAISSERecoveryNextTurnEnabled: "false"}}, s.cfg)
	a := newStreamLineageHTTPAccount()
	body := history400Body(history400Input, true)
	c, _ := newStreamLineageTestContext("sse-effort")
	c.Set("api_key", &APIKey{ID: 11, AllowLongContext: true})
	ctx := s.WithOpenAIAgentMessageRecovery(context.Background(), c, body, "sse-effort", "gpt-5.1")
	c.Request = c.Request.WithContext(ctx)
	_, err := s.Forward(ctx, c, a, body)
	require.Error(t, err)
	require.Equal(t, 2, u.callCount)
	require.Contains(t, string(u.bodies[0]), "AAAA-fixture-1111")
	require.NotContains(t, string(u.bodies[1]), "AAAA-fixture-1111")
	require.Contains(t, string(u.bodies[1]), "BBBB-fixture-2222")
}

func TestOpenAISSERecoveryPreservedReasoningID(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	upstream := &httpUpstreamSequenceRecorder{responses: []*http.Response{
		newStreamLineageSSEResponse(sseRecoveryProviderFailure("")),
		newStreamLineageSSEResponse(streamLineageDoneEvent),
		newStreamLineageSSEResponse(streamLineageDoneEvent),
	}}
	svc := newStreamLineageHTTPService(upstream)
	svc.settingService = NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAIPreserveReasoningID: "true"}}, svc.cfg)
	body := []byte(`{"store":false,"model":"gpt-5.1","stream":true,"input":[{"type":"reasoning","id":"rs_stale","encrypted_content":"stale","summary":[]},{"role":"user","content":"continue"}]}`)
	for range 2 {
		c, _ := newStreamLineageTestContext("sse-reasoning-replay")
		_, err := svc.Forward(t.Context(), c, newStreamLineageHTTPAccount(), body)
		require.NoError(t, err)
	}
	require.Len(t, upstream.bodies, 3)
	require.Equal(t, "rs_stale", gjson.GetBytes(upstream.bodies[0], "input.0.id").String())
	for _, replay := range upstream.bodies[1:] {
		require.JSONEq(t, `{"type":"reasoning","summary":[]}`, gjson.GetBytes(replay, "input.0").Raw)
		require.Equal(t, "continue", gjson.GetBytes(replay, "input.1.content").String())
	}
}
