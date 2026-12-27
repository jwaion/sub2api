//go:build unit

package service

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	frameGuardBody           = `{"model":"gpt-5.1","stream":true,"store":false,"input":[{"type":"message","role":"user","content":"Report the total"}]}`
	frameGuardAdmissionError = `{"type":"admission_unavailable","code":"upstream_http_503","status":503,"status_code":503,"message":"Account eligibility changed; please retry with complete context"}`
	frameGuardBare           = "event: error\ndata: " + `{"type":"error","error":` + frameGuardAdmissionError + `}` + "\n\n"
	frameGuardFailed         = `{"type":"response.failed","response":{"id":"resp_rejected","status":"failed","error":` + frameGuardAdmissionError + `}}`
	frameGuardCompleted      = `{"type":"response.completed","response":{"id":"resp_accepted","status":"completed","model":"gpt-5.1","error":null,"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"18"}]}],"usage":{"input_tokens":5,"output_tokens":3}}}`
)

func newFrameGuardService(u *httpUpstreamSequenceRecorder, enabled bool, timeout int) *OpenAIGatewayService {
	s := newStreamLineageHTTPService(u)
	s.cfg.Gateway.OpenAIFirstOutputTimeoutSeconds = timeout
	s.settingService = NewSettingService(&history400SettingsRepo{values: map[string]string{
		SettingKeyOpenAIAdmissionRecoveryEnabled: fmt.Sprint(enabled),
		SettingKeyOpenAIAdmissionRecoveryDelayMS: "0",
	}}, s.cfg)
	return s
}

func TestOpenAISSERecoveryFrameGuards(t *testing.T) {
	const (
		mismatch         = "event: error\ndata: " + `{"type":"error","error":{"code":"invalid_encrypted_content","item_id":"rs_other","message":"Encrypted reasoning rejected"}}` + "\n\n"
		redacted         = "event: response.failed\ndata: " + `{"type":"response.failed","response":{"status":"failed","error":{"code":"invalid_encrypted_content","type":"invalid_request_error","message":"Upstream encrypted content error (details redacted)"}}}` + "\n\n"
		completed        = "event: response.completed\ndata: " + frameGuardCompleted + "\n\n"
		failed           = "event: response.failed\ndata: " + frameGuardFailed + "\n\n"
		duplicateUsage   = "data: " + `{"type":"response.in_progress","response":{"usage":null,"usage":{"input_tokens":7}}}` + "\n\n"
		meteredHeartbeat = "event: keepalive\ndata: " + `{"type":"keepalive","usage":{"input_tokens":7}}` + "\n\n"
		meteredProgress  = "data: " + `{"type":"response.in_progress","response":{"usage":{"input_tokens":7}}}` + "\n\n"
		toolProgress     = "data: " + `{"type":"response.in_progress","response":{"output":[{"type":"function_call","name":"submit","arguments":"{}"}]}}` + "\n\n"
		disguisedOutput  = "event: keepalive\ndata: " + `{"type":"keepalive","delta":"already delivered"}` + "\n\n"
	)
	meteredFailed := strings.Replace(failed, `"status":"failed"`, `"status":"failed","usage":{"input_tokens":7}`, 1)
	for _, tc := range []struct {
		name, stream                          string
		oauth, disabled, encrypted, readError bool
		success, meteredFailure, enhancedOff  bool
	}{
		{name: "OAuth conflicting target before redaction", oauth: true, encrypted: true, stream: mismatch + redacted},
		{name: "API key conflicting target before redaction", encrypted: true, stream: mismatch + redacted},
		{name: "OAuth multiple bare errors before admission", oauth: true, stream: mismatch + frameGuardBare + failed},
		{name: "OAuth success supersedes bare admission", oauth: true, stream: frameGuardBare + completed, success: true},
		{name: "OAuth success with admission disabled", oauth: true, disabled: true, stream: frameGuardBare + completed, success: true},
		{name: "OAuth metered terminal supersedes bare admission", oauth: true, stream: frameGuardBare + meteredFailed, meteredFailure: true},
		{name: "OAuth bare admission missing blank line", oauth: true, stream: strings.TrimSuffix(frameGuardBare, "\n")},
		{name: "OAuth bare admission unexpected EOF", oauth: true, stream: frameGuardBare, readError: true},
		// Each document is independently typed so the real scanner repairs the line.
		{name: "concatenated success", stream: "data: " + `{"type":"response.created","response":{"id":"resp_accepted"}}` + frameGuardCompleted + "\n\n", success: true},
		{name: "concatenated success after pending ping header", stream: "event: ping\ndata: " + `{"type":"ping"}` + frameGuardCompleted + "\n\n", success: true},
		{name: "concatenated admission and completion", stream: "data: " + frameGuardFailed + frameGuardCompleted + "\n\n"},
		{name: "concatenated encrypted rejection and completion", encrypted: true, stream: "data: " + encryptedSSERetryFailure + frameGuardCompleted + "\n\n"},
		{name: "duplicate nested usage before admission", stream: duplicateUsage + failed},
		{name: "duplicate nested usage before encrypted rejection", encrypted: true, stream: duplicateUsage + encryptedSSERetryEvent(encryptedSSERetryFailure)},
		{name: "metered heartbeat missing terminal", stream: meteredHeartbeat},
		{name: "metered heartbeat unexpected EOF", stream: meteredHeartbeat, readError: true},
		{name: "first attempt metered progress missing terminal", stream: meteredProgress},
		{name: "first attempt metered progress unexpected EOF", stream: meteredProgress, readError: true},
		{name: "first attempt tool progress unexpected EOF", stream: toolProgress, readError: true},
		{name: "keepalive with output before admission", stream: disguisedOutput + failed},
		{name: "keepalive with output before admission enhanced off", stream: disguisedOutput + failed, enhancedOff: true},
		{name: "keepalive with output before encrypted rejection enhanced off", stream: disguisedOutput + encryptedSSERetryEvent(encryptedSSERetryFailure), enhancedOff: true, encrypted: true},
	} {
		for _, timeout := range []int{0, 5} {
			t.Run(fmt.Sprintf("%s/timeout=%d", tc.name, timeout), func(t *testing.T) {
				first := newStreamLineageSSEResponse(tc.stream)
				if tc.readError {
					first.Body = io.NopCloser(io.MultiReader(first.Body, iotest.ErrReader(io.ErrUnexpectedEOF)))
				}
				u := &httpUpstreamSequenceRecorder{responses: []*http.Response{
					first, newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent),
				}}
				s := newFrameGuardService(u, !tc.disabled, timeout)
				if tc.enhancedOff {
					s.settingService = NewSettingService(&history400SettingsRepo{values: map[string]string{
						SettingKeyOpenAIAdmissionRecoveryEnabled:         "true",
						SettingKeyOpenAIAdmissionRecoveryDelayMS:         "0",
						SettingKeyOpenAISSERecoveryEnhancedOutputEnabled: "false",
					}}, s.cfg)
				}
				account := newStreamLineageHTTPAccount()
				if tc.oauth {
					account.Type = AccountTypeOAuth
					account.Credentials["access_token"] = "fixture-token"
				}
				body := frameGuardBody
				if tc.encrypted {
					body = streamLineageTestBody
				}
				c, rec := newStreamLineageTestContext(tc.name)
				result, err := s.Forward(t.Context(), c, account, []byte(body))
				wire := rec.Body.String()
				require.Equal(t, 1, u.callCount, wire)
				// A generic failover escapes Forward with only one physical send
				// and would let the handler replay on another account.
				var failover *UpstreamFailoverError
				require.NotErrorAs(t, err, &failover, wire)
				require.NotContains(t, wire, "resp_stream_lineage_ok")
				if tc.oauth {
					require.NotContains(t, wire, "event: error\n")
				}
				if tc.success {
					require.NoError(t, err)
					require.NotNil(t, result)
					require.Equal(t, 5, result.Usage.InputTokens)
					require.Equal(t, 3, result.Usage.OutputTokens)
					require.Equal(t, 1, strings.Count(wire, `"type":"response.completed"`), wire)
					require.Contains(t, wire, `"text":"18"`)
					require.NotContains(t, wire, "admission_unavailable")
					require.NotContains(t, wire, "response.failed")
					return
				}
				require.Error(t, err)
				require.NotContains(t, wire, "response.completed")
				if strings.HasPrefix(tc.stream, disguisedOutput) {
					require.Equal(t, 1, strings.Count(wire, `"delta":"already delivered"`), wire)
					require.Equal(t, 1, strings.Count(wire, `"type":"response.failed"`), wire)
					require.Less(t, strings.Index(wire, "already delivered"), strings.Index(wire, "response.failed"))
				}
				if tc.meteredFailure {
					require.Equal(t, 1, strings.Count(wire, `"type":"response.failed"`), wire)
					require.Contains(t, wire, "resp_rejected")
					raw, _ := c.Get(OpsUpstreamErrorsKey)
					events, _ := raw.([]*OpsUpstreamErrorEvent)
					require.NotEmpty(t, events)
					d := events[0].SSERecovery
					require.NotNil(t, d)
					require.Equal(t, "usage_observed", d.Reason)
					require.Equal(t, 1, d.Attempts)
					require.False(t, d.RetryScheduled)
				}
			})
		}
	}
}

func TestOpenAISSERecoveryOAuthFailureEndsWithoutEOF(t *testing.T) {
	failed := strings.Replace(frameGuardFailed, `"status":"failed"`, `"status":"failed","usage":{"input_tokens":7}`, 1)
	first := newStreamLineageSSEResponse(frameGuardBare, "event: response.failed\ndata: "+failed+"\n\n")
	// MultiReader keeps the next read separate. With synchronous scanning,
	// consuming this comment would mean waiting for more data after the terminal.
	const comment = ": still connected\n\n"
	tail := strings.NewReader(comment)
	first.Body = io.NopCloser(io.MultiReader(first.Body, tail))
	u := &httpUpstreamSequenceRecorder{responses: []*http.Response{first}}
	s := newFrameGuardService(u, true, 0)
	account := newStreamLineageHTTPAccount()
	account.Type = AccountTypeOAuth
	account.Credentials["access_token"] = "fixture-token"
	c, rec := newStreamLineageTestContext("oauth-failed-without-eof")
	_, err := s.Forward(t.Context(), c, account, []byte(frameGuardBody))
	wire := rec.Body.String()
	require.Error(t, err)
	require.Equal(t, 1, u.callCount)
	require.Equal(t, len(comment), tail.Len(), "unexpected read after response.failed")
	require.NotContains(t, wire, "event: error\n")
	require.Equal(t, 1, strings.Count(wire, `"type":"response.failed"`), wire)
	require.Contains(t, wire, "resp_rejected")
}

func TestOpenAISSERecoveryNamedHeartbeatThenHTTP400(t *testing.T) {
	const ping = "event: ping\ndata: " + `{"type":"ping"}` + "\n\n"
	badRequest := newStreamLineageSSEResponse(`{"error":{"type":"invalid_request_error","code":"invalid_value","message":"Invalid input value"}}`)
	badRequest.StatusCode = http.StatusBadRequest
	badRequest.Header.Set("Content-Type", "application/json")
	u := &httpUpstreamSequenceRecorder{responses: []*http.Response{
		newStreamLineageSSEResponse(ping, "event: response.failed\ndata: "+frameGuardFailed+"\n\n"),
		badRequest,
		newStreamLineageSSEResponse(streamLineageDeltaEvent, streamLineageDoneEvent),
	}}
	s := newFrameGuardService(u, true, 0)
	c, rec := newStreamLineageTestContext("named-heartbeat-http-400")
	defer WrapOpenAIResponsesHeaderWait(c, true)()
	_, err := s.Forward(t.Context(), c, newStreamLineageHTTPAccount(), []byte(frameGuardBody))
	wire := rec.Body.String()
	require.Error(t, err)
	var failover *UpstreamFailoverError
	require.NotErrorAs(t, err, &failover)
	require.Equal(t, 2, u.callCount, wire)
	require.JSONEq(t, string(u.bodies[0]), string(u.bodies[1]))
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, strings.HasPrefix(wire, ping), wire)
	require.NotContains(t, wire, "resp_rejected")
	require.NotContains(t, wire, "admission_unavailable")
	require.Equal(t, 1, strings.Count(wire, "event: response.failed\n"), wire)
	var types []string
	for _, line := range strings.Split(wire, "\n") {
		if line == "" || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, ":") {
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		require.True(t, ok, "non-SSE bytes after HTTP 200: %q", line)
		kind := gjson.Get(data, "type").String()
		types = append(types, kind)
		if kind == "response.failed" {
			require.Equal(t, "invalid_value", gjson.Get(data, "response.error.code").String())
		}
	}
	require.Equal(t, []string{"ping", "response.failed"}, types, wire)
}

func TestOpenAISSERecoveryUncommittedRetryHTTPHeaders(t *testing.T) {
	resp := newStreamLineageSSEResponse(sseAdmission503)
	resp.StatusCode = http.StatusServiceUnavailable
	resp.Header.Set("Content-Type", "application/json")
	u := &httpUpstreamSequenceRecorder{responses: []*http.Response{
		newStreamLineageSSEResponse(encryptedSSERetryEvent(sseAdmissionEvent)), resp,
	}}
	s := newFrameGuardService(u, true, 0)
	s.settingService = NewSettingService(&history400SettingsRepo{values: map[string]string{
		SettingKeyOpenAIAdmissionRecoveryEnabled:         "true",
		SettingKeyOpenAIAdmissionRecoveryFailoverEnabled: "false",
		SettingKeyOpenAIAdmissionRecoveryDelayMS:         "0",
	}}, s.cfg)
	c, rec := newStreamLineageTestContext("admission-http-final")
	c.Header("Cache-Control", "private")
	_, err := s.Forward(t.Context(), c, newStreamLineageHTTPAccount(), []byte(frameGuardBody))
	require.Error(t, err)
	require.Equal(t, 2, u.callCount)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	require.Equal(t, "private", rec.Header().Get("Cache-Control"))
	require.Empty(t, rec.Header().Get("X-Accel-Buffering"))
	require.JSONEq(t, sseAdmission503, rec.Body.String())
}
