//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const sseAdmissionSimple = `{"model":"gpt-5.1","stream":true,"store":false,"input":[{"role":"user","content":"hello"}]}`
const sseAdmission503 = `{"error":{"type":"admission_unavailable","message":"Account eligibility changed; please retry with complete context"}}`
const sseAdmissionEvent = `{"type":"response.failed","response":{"status":"failed","error":{"code":"upstream_http_503","type":"admission_unavailable","status":503,"status_code":503,"message":"Account eligibility changed; please retry with complete context"}}}`

func TestOpenAISSERecoveryAdmissionValidation(t *testing.T) {
	for _, tc := range []struct {
		event, payload string
		matched, valid bool
	}{
		{"http", sseAdmission503, true, true},
		{"response.failed", sseAdmissionEvent, true, true},
		{"response.failed", strings.Replace(sseAdmissionEvent, `"status":503`, `"status":429`, 1), true, false},
		{"response.failed", strings.Replace(sseAdmissionEvent, `"status":503`, `"status":503,"status":400`, 1), true, false},
		{"response.failed", strings.Replace(sseAdmissionEvent, `"status":"failed"`, `"status":"completed"`, 1), true, false},
		{"error", sseAdmission503, true, false},
		{"error", strings.Replace(sseAdmission503, "admission_unavailable", "server_error", 1), false, false},
	} {
		matched, valid := openAISSEAdmissionRejection([]byte(tc.payload), tc.event)
		require.Equal(t, tc.matched, matched, tc.payload)
		require.Equal(t, tc.valid, valid, tc.payload)
	}
}
func TestOpenAISSERecoveryAdmissionBudgets(t *testing.T) {
	const redacted = `{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content","type":"invalid_request_error","message":"Upstream encrypted content error (details redacted)"}}}`
	const history = `{"model":"gpt-5.1","stream":true,"input":[{"type":"reasoning","encrypted_content":"fixture-stale","summary":[]},{"role":"user","content":"Continue"}]}`
	for _, tc := range []struct {
		name, body string
		errors     []string
		calls      int
		success    bool
	}{
		{"direct HTTP 503", sseAdmissionSimple, []string{sseAdmission503}, 2, true},
		{"HTTP with provider pointer", strings.Replace(sseAdmissionSimple, `"input"`, `"conversation":"c","input"`, 1), []string{sseAdmission503}, 1, false},
		{"metered direct HTTP 503", sseAdmissionSimple, []string{strings.Replace(sseAdmission503, `"error":`, `"usage":{"input_tokens":5},"error":`, 1)}, 1, false},
		{"503 then encrypted", history, []string{sseAdmissionEvent, redacted}, 3, true},
		{"503 then encrypted then 503", history, []string{sseAdmissionEvent, redacted, sseAdmissionEvent}, 3, false},
		{"encrypted then 503", history, []string{redacted, sseAdmissionEvent}, 2, false},
		{"admission never crosses encrypted route", history, []string{sseAdmissionEvent, sseAdmissionEvent}, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &httpUpstreamSequenceRecorder{}
			for _, msg := range tc.errors {
				resp := newStreamLineageSSEResponse(encryptedSSERetryEvent(msg))
				if !strings.Contains(msg, `"type":"response.failed"`) {
					resp = newStreamLineageSSEResponse(msg)
					resp.Header.Set("Content-Type", "application/json")
					resp.StatusCode = 503
				}
				u.responses = append(u.responses, resp)
			}
			u.responses = append(u.responses, newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent))
			c, rec := newStreamLineageTestContext("original")
			s := newFrameGuardService(u, true, 0)
			_, err := s.Forward(t.Context(), c, newStreamLineageHTTPAccount(), []byte(tc.body))
			require.Equal(t, tc.calls, u.callCount, rec.Body.String())
			var failover *UpstreamFailoverError
			require.NotErrorAs(t, err, &failover)
			if tc.success {
				require.NoError(t, err)
				require.NotContains(t, rec.Body.String(), "response.failed")
				require.Contains(t, rec.Body.String(), "response.completed")
				if tc.calls == 3 {
					require.NotContains(t, string(u.bodies[2]), "fixture-stale")
				}
			} else {
				require.Error(t, err)
			}
			raw, _ := c.Get(OpsUpstreamErrorsKey)
			events, ok := raw.([]*OpsUpstreamErrorEvent)
			require.True(t, ok)
			require.NotEmpty(t, events)
			d := events[0].SSERecovery
			require.NotNil(t, d)
			require.Equal(t, tc.calls, d.Attempts)
			if tc.success {
				require.Equal(t, "recovered", d.Outcome)
			} else {
				require.NotEqual(t, "recovered", d.Outcome)
			}
		})
	}
}

func TestOpenAISSERecoveryAdmissionCanceledDuringBackoff(t *testing.T) {
	u := &httpUpstreamSequenceRecorder{responses: []*http.Response{newStreamLineageSSEResponse(encryptedSSERetryEvent(sseAdmissionEvent)), newStreamLineageSSEResponse(streamLineageDoneEvent)}}
	c, _ := newStreamLineageTestContext("delay")
	s := newStreamLineageHTTPService(u)
	s.settingService = NewSettingService(&history400SettingsRepo{values: map[string]string{SettingKeyOpenAIAdmissionRecoveryEnabled: "true", SettingKeyOpenAIAdmissionRecoveryDelayMS: "3000"}}, s.cfg)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	timer := time.AfterFunc(100*time.Millisecond, cancel)
	defer timer.Stop()
	_, err := s.Forward(ctx, c, newStreamLineageHTTPAccount(), []byte(sseAdmissionSimple))
	require.True(t, errors.Is(err, context.Canceled))
	require.Equal(t, 1, u.callCount)
}

func TestOpenAISSERecoveryAdmissionHint(t *testing.T) {
	s := newFrameGuardService(&httpUpstreamSequenceRecorder{responses: []*http.Response{newStreamLineageSSEResponse(streamLineageDeltaEvent, encryptedSSERetryEvent(sseAdmissionEvent))}}, true, 0)
	group := int64(6)
	key := &APIKey{ID: 2, UserID: 8, GroupID: &group, AllowLongContext: true}
	c, _ := newStreamLineageTestContext("s1")
	c.Set("api_key", key)
	a := newStreamLineageHTTPAccount()
	a.GroupIDs = []int64{group}
	body := []byte(sseAdmissionSimple)
	_, err := s.Forward(t.Context(), c, a, body)
	require.Error(t, err)
	for _, id := range []string{"s2", "s1", "s1"} {
		next, _ := newStreamLineageTestContext(id)
		next.Set("api_key", key)
		hit := s.RecheckOpenAIAdmissionPreference(t.Context(), next, body)
		require.Equal(t, id == "s1", hit)
		if hit {
			require.False(t, s.RecheckOpenAIAdmissionPreference(t.Context(), next, body))
			break
		}
	}
}

func TestOpenAISSERecoveryLocalAdmissionGuard(t *testing.T) {
	for _, tc := range []struct {
		name, reason, body, turn string
		sent                     int
		allow                    bool
	}{
		{"stale account", "account_ineligible", sseAdmissionSimple, "", 0, true},
		{"model blocked", "model_rate_limited", sseAdmissionSimple, "", 0, true},
		{"utf8 escaped", "account_ineligible", strings.Replace(sseAdmissionSimple, "hello", `\u4f60\u597d`, 1), "", 0, true},
		{"state read failure", "latest_state_unavailable", sseAdmissionSimple, "", 0, false},
		{"policy", "model_not_allowed_in_group", sseAdmissionSimple, "", 0, false},
		{"already sent", "account_ineligible", sseAdmissionSimple, "", 1, false},
		{"opaque reasoning", "account_ineligible", streamLineageTestBody, "", 0, false},
		{"turn token", "account_ineligible", sseAdmissionSimple, "private", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newStreamLineageTestContext("admission")
			c.Request.Header.Set("X-Codex-Turn-State", tc.turn)
			s := newFrameGuardService(nil, true, 0)
			b := s.streamRecoveryBudget(t.Context(), c)
			b.sent = tc.sent
			err := s.initialStreamAdmissionError(t.Context(), c, newStreamLineageHTTPAccount(), []byte(tc.body), denyOpenAITurn(tc.reason))
			require.Equal(t, tc.allow, IsOpenAIInitialAdmissionRejection(err))
			require.Equal(t, tc.allow, b.fallback)
			_, logged := c.Get(OpsUpstreamErrorsKey)
			require.False(t, logged)
		})
	}
}
func TestOpenAISSERecoveryCommittedEvent(t *testing.T) {
	const ping = "event: ping\ndata: {}\n\n"
	u := &httpUpstreamSequenceRecorder{responses: []*http.Response{
		newStreamLineageSSEResponse(ping, streamLineageDeltaEvent, encryptedSSERetryEvent(sseAdmissionEvent)),
	}}
	c, rec := newStreamLineageTestContext("committed")
	_, err := newFrameGuardService(u, true, 0).Forward(t.Context(), c, newStreamLineageHTTPAccount(), []byte(sseAdmissionSimple))
	require.Error(t, err)
	require.Equal(t, 1, u.callCount)
	require.Contains(t, rec.Body.String(), "partial")
	events, ok := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
	require.True(t, ok)
	require.NotEmpty(t, events)
	d := events[0].SSERecovery
	require.NotNil(t, d)
	require.Equal(t, "ping", d.FirstEvent)
	require.Equal(t, "response.output_text.delta", d.CommitEvent)
	require.Equal(t, "text", d.CommitReason)
	require.Equal(t, 1, d.HeartbeatCount)
	require.Equal(t, len(streamLineageDeltaEvent), d.OutputBytes)
	require.Equal(t, "skipped", d.Outcome)
}
func TestOpenAISSERecoveryDirectAdmissionOff(t *testing.T) {
	resp := newStreamLineageSSEResponse(sseAdmission503)
	resp.StatusCode = 503
	resp.Header.Set("Content-Type", "application/json")
	u := &httpUpstreamSequenceRecorder{responses: []*http.Response{resp}}
	c, rec := newStreamLineageTestContext("direct-disabled")
	_, err := newFrameGuardService(u, false, 0).Forward(t.Context(), c, newStreamLineageHTTPAccount(), []byte(sseAdmissionSimple))
	require.Error(t, err)
	var failover *UpstreamFailoverError
	require.NotErrorAs(t, err, &failover)
	require.Equal(t, 1, u.callCount)
	require.Equal(t, 503, rec.Code)
	require.JSONEq(t, sseAdmission503, rec.Body.String())
}
