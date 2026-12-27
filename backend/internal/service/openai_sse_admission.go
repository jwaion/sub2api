package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	openAISSEBudgetKey                                 = "openai_native_responses_recovery"
	openAISSEMaxSends                                  = 3
	openAIAdmissionMessage                             = "Account eligibility changed; please retry with complete context"
	OpenAIAdmissionFailoverReason GatewayFailureReason = "upstream_admission_unavailable"
)

// Owned by the request goroutine. Internal HTTP loops and scheduler re-entry
// must see the same switches, physical send count and consumed opportunities.
type openAISSEBudget struct {
	settings                            OpenAISSERecoverySettings
	sent                                int
	same, fallback, encrypted, filtered bool
	rejectedAccount                     int64
	done                                bool
}

func openAISSEBudgetFrom(c *gin.Context) *openAISSEBudget {
	if c == nil {
		return nil
	}
	v, _ := c.Get(openAISSEBudgetKey)
	b, _ := v.(*openAISSEBudget)
	return b
}

func (s *OpenAIGatewayService) streamRecoveryBudget(ctx context.Context, c *gin.Context) *openAISSEBudget {
	if b := openAISSEBudgetFrom(c); b != nil {
		return b
	}
	b := &openAISSEBudget{settings: s.settingService.GetOpenAISSERecoverySettings(ctx)}
	c.Set(openAISSEBudgetKey, b)
	return b
}

func (b *openAISSEBudget) active() bool {
	return b != nil && (b.same || b.fallback || b.encrypted || b.filtered)
}

// An authoritative admission refusal may precede the first rejection of
// encrypted history. It counts as a send but not as a history rewrite.
func (b *openAISSEBudget) canRepairHistory(attempts int) bool {
	if b != nil && (b.exhausted() || b.encrypted) {
		return false
	}
	return attempts == 1 || (attempts == 2 && b != nil && b.same && b.sent == 2)
}

func (b *openAISSEBudget) exhausted() bool { return b != nil && b.sent >= openAISSEMaxSends }

// Called on every handler exit, including failure to select a backup account.
func FinishOpenAIStreamRecovery(c *gin.Context) {
	if b := openAISSEBudgetFrom(c); b != nil && b.active() && !b.done {
		finishOpenAISSERecoveryDiagnostics(c, "failed", b.sent)
		b.done = true
	}
}

// A reselected account cannot start a new failover chain or escape the
// original native HTTP transport by delegating a request with hidden state.
func OpenAIStreamRecoveryStopsFailover(c *gin.Context, err *UpstreamFailoverError) bool {
	b := openAISSEBudgetFrom(c)
	return b.active() && (b.exhausted() || err == nil || err.Reason != OpenAIAdmissionFailoverReason)
}

func openAIAdmissionReplaySafe(ctx context.Context, body []byte) bool {
	if openAISSEHistoryProtected(ctx) || !openAIWSFullHistoryPayloadPortable(body) {
		return false
	}
	if a := openAIAgentRecoveryFromContext(ctx); a != nil && (a.owner != nil || len(a.outputs) > 0 || (a.delivery != nil && len(a.delivery.keys) > 0)) {
		return false
	}
	input := gjson.GetBytes(body, "input")
	if input.Type == gjson.String {
		return strings.TrimSpace(input.String()) != ""
	}
	user := false
	for _, item := range input.Array() {
		switch item.Get("type").String() {
		case "", "message":
			if item.Get("role").String() == "user" && openAI409ReadableText(item.Get("content")) {
				user = true
			}
		case "reasoning":
			// Opaque reasoning can only be submitted again to the exact admitted
			// credential; cross-account dispatch has a stricter check below.
		default:
			return false
		}
	}
	return user
}

// Always leave infrastructure failures, policy/capability denials and
// anything after an upstream send outside the local reselect allowlist.
func (s *OpenAIGatewayService) initialStreamAdmissionError(ctx context.Context, c *gin.Context, account *Account, body []byte, err error) error {
	var denied *OpenAITurnAdmissionError
	if !errors.As(err, &denied) || !openAINativeRecoveryRequest(ctx, c, account, gjson.GetBytes(body, "stream").Bool()) || s.openAILegacyCompatibility() {
		return markOpenAIInitialAdmissionError(err)
	}
	switch denied.Reason {
	case "account_binding_changed", "account_ineligible", "account_runtime_blocked", "model_runtime_blocked", "model_rate_limited", "credential_parent_ineligible":
	default:
		return err
	}
	b := s.streamRecoveryBudget(ctx, c)
	if b.sent != 0 || b.active() || !b.settings.AdmissionEnabled || !b.settings.AdmissionFailoverEnabled {
		if b.sent == 0 && !b.active() && !b.settings.AdmissionEnabled {
			return markOpenAIInitialAdmissionError(err)
		}
		return err
	}
	if c.Writer.Written() || ctx.Err() != nil || c.Request.Context().Err() != nil || !openAIAdmissionReplaySafe(ctx, body) || openAIWSHandshakeHasOpaqueResource(gjson.ParseBytes(body), 0) || c.GetHeader("X-Codex-Turn-State") != "" {
		return err
	}
	b.fallback = true
	b.rejectedAccount = account.ID
	APIKeyGroupFailoverFromContext(ctx).Close()
	// No upstream attempt has happened yet. Do not create a provider fault.
	marked := *denied
	marked.initialHTTPForward = true
	return &marked
}

// The first result identifies admission-shaped frames so contradictory
// diagnostics never fall through to the ordinary generic 5xx retry policy.
// The second authorizes consideration of a retry, not the retry itself.
func openAISSEAdmissionRejection(data []byte, event string) (bool, bool) {
	root := gjson.ParseBytes(data)
	e := root.Get("error")
	if event == "response.failed" {
		e = root.Get("response.error")
	} else if event == "error" && !e.IsObject() {
		e = root
	}
	if e.Get("type").String() != "admission_unavailable" && e.Get("code").String() != "admission_unavailable" {
		return false, false
	}
	if len(data) > 65536 || !openAIEncryptedJSONUnambiguous(data) || (event != "http" && event != "error" && event != "response.failed") {
		return true, false
	}
	if event == "response.failed" && (root.Get("response.status").String() != "failed" || root.Get("error").Exists()) {
		return true, false
	}
	if event != "http" && root.Get("type").Exists() && root.Get("type").String() != event {
		return true, false
	}
	if e.Raw != root.Raw && (root.Get("code").Exists() || root.Get("message").Exists()) {
		return true, false
	}
	if root.Get("response.code").Exists() || root.Get("response.message").Exists() || (event != "response.failed" && root.Get("response").Exists()) {
		return true, false
	}
	if !openAISSEOnlyFields(e, "code", "type", "message", "status", "status_code", "upstream_code", "param", "request_id", "upstream_request_id", "sequence_number") || e.Get("param").Type != gjson.Null {
		return true, false
	}
	confirmed := event == "http" || e.Get("code").String() == "upstream_http_503" || root.Get("response.status_code").String() == "503"
	for _, path := range openAIStreamErrorStatusPaths {
		v := root.Get(path)
		confirmed = confirmed || v.String() == "503"
		if v.Type != gjson.Null && v.String() != "503" && (path != "status" || v.String() != "failed") {
			return true, false
		}
	}
	if code := root.Get("response.status_code"); code.Type != gjson.Null && code.String() != "503" {
		return true, false
	}
	if e.Get("type").String() != "admission_unavailable" || e.Get("message").String() != openAIAdmissionMessage {
		return true, false
	}
	for _, code := range []gjson.Result{e.Get("code"), e.Get("upstream_code"), root.Get("upstream_code"), root.Get("response.upstream_code")} {
		if code.Type != gjson.Null && code.Type != gjson.String {
			return true, false
		}
		switch code.String() {
		case "", "admission_unavailable", "upstream_http_503":
		default:
			return true, false
		}
	}
	return true, confirmed
}

type openAIAdmissionRetrySignal struct{ fallback bool }

func (*openAIAdmissionRetrySignal) Error() string { return "upstream refused admission before output" }

func (r *openAISSERecovery) admission(ctx context.Context, s *OpenAIGatewayService, c *gin.Context, account *Account, body []byte, event string, valid, output, risk, used, gone bool) *openAIAdmissionRetrySignal {
	b := r.budget
	d := r.snapshot(c, "admission", event, output, risk, used)
	d.Reason = "admission_unavailable"
	d.RecordReason = "not_applicable"
	defer func() { r.diagnostic = d; setOpenAISSERecoveryDiagnostic(c, &d) }()
	APIKeyGroupFailoverFromContext(ctx).Close()
	switch {
	case !r.settings.AdmissionEnabled:
		d.Decision, d.Reason = "disabled", "admission_disabled"
	case r.unexpectedEgress:
		d.Reason = "route_changed"
	case !valid:
		d.Reason = "invalid_rejection"
	case gone || ctx.Err() != nil || c.Request.Context().Err() != nil || OpenAIHeaderWaitDisconnected(c):
		d.Reason = "disconnected"
	case used:
		d.Reason = "usage_observed"
	case risk:
		d.Reason = "execution_risk"
	case output || openAIStreamClientOutputStarted(c, false) || IsResponseCommitted(c):
		d.Reason = "output_started"
		// A hint can only suppress sticky preference on the next self-contained
		// turn. It does not clear a pointer or disqualify an account globally.
		if r.settings.AdmissionFailoverEnabled && !r.uncertainFrame {
			if scope := openAIAdmissionHintScope(ctx, c, r.source); scope != "" && openAIAdmissionReplaySafe(ctx, r.source) && !openAIWSHandshakeHasOpaqueResource(gjson.ParseBytes(r.source), 0) && markOpenAISSESuspect(ctx, s.getOpenAIWSStateStore(), scope, scope, time.Minute) {
				d.NextTurnRecorded = true
				d.RecordReason = "recorded"
			}
		}
	case b == nil || b.exhausted() || b.encrypted || b.filtered:
		d.Reason = "shared_budget"
	case !openAIAdmissionReplaySafe(ctx, body) || (len(r.source) > 0 && !openAIAdmissionReplaySafe(ctx, r.source)):
		d.Reason = "unsafe_context"
	case !b.same && !b.fallback && r.settings.AdmissionSameAccountEnabled:
		b.same = true
		d.RetryScheduled, d.Decision = true, "retry_admission"
		return &openAIAdmissionRetrySignal{}
	case !b.fallback && r.settings.AdmissionFailoverEnabled && !openAIWSHandshakeHasOpaqueResource(gjson.ParseBytes(body), 0) && !openAIWSHandshakeHasOpaqueResource(gjson.ParseBytes(r.source), 0) && c.GetHeader("X-Codex-Turn-State") == "":
		b.fallback = true
		b.rejectedAccount = account.ID
		d.RetryScheduled, d.Decision = true, "failover_admission"
		return &openAIAdmissionRetrySignal{fallback: true}
	default:
		d.Reason = "no_fallback"
	}
	return nil
}

func (r *openAISSERecovery) performAdmission(ctx context.Context, c *gin.Context, account *Account, resp *http.Response, signal *openAIAdmissionRetrySignal) error {
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	kind := "retry"
	if signal.fallback {
		kind = "failover"
	}
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{ProxyID: opsUpstreamProxyID(account), ProxyName: opsUpstreamProxyName(account),
		Platform: account.Platform, AccountID: account.ID, AccountName: account.Name, UpstreamStatusCode: 503,
		UpstreamRequestID: resp.Header.Get("x-request-id"), Kind: kind, Reason: "admission_unavailable", Message: openAIAdmissionMessage})
	setOpenAISSERecoveryDiagnostic(c, nil)
	if !signal.fallback && r.settings.AdmissionDelayMS > 0 {
		timer := time.NewTimer(time.Duration(r.settings.AdmissionDelayMS) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.Request.Context().Done():
			return c.Request.Context().Err()
		case <-timer.C:
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if c.Request.Context().Err() != nil {
		return c.Request.Context().Err()
	}
	if IsResponseCommitted(c) || openAIStreamClientOutputStarted(c, false) || OpenAIHeaderWaitDisconnected(c) {
		return errors.New("admission retry revoked after delivery")
	}
	if signal.fallback {
		return &UpstreamFailoverError{StatusCode: http.StatusServiceUnavailable, ClientStatusCode: http.StatusServiceUnavailable,
			ClientMessage: openAIAdmissionMessage, ResponseBody: []byte(`{"error":{"type":"admission_unavailable","message":"Account eligibility changed; please retry with complete context"}}`),
			NextAccountAction: NextAccountRetry, Reason: OpenAIAdmissionFailoverReason, Scope: GatewayFailureScopeRequest, SafeToFailoverAfterWrite: true}
	}
	resetNativeSearchAttempt(c, account)
	return nil
}

// A typed refusal that exhausted the policy must not re-enter generic 5xx
// scheduling through the account cooldown or error passthrough branches.
func (r *openAISSERecovery) writeAdmissionFailure(c *gin.Context, account *Account, resp *http.Response) error {
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{AccountID: account.ID, AccountName: account.Name, Platform: account.Platform,
		UpstreamStatusCode: 503, UpstreamRequestID: resp.Header.Get("x-request-id"), Kind: "http_error", Reason: "admission_unavailable", Message: openAIAdmissionMessage})
	status, code, message := http.StatusServiceUnavailable, "admission_unavailable", openAIAdmissionMessage
	if r.diagnostic.Reason == "invalid_rejection" || r.diagnostic.HasUsage || r.diagnostic.ExecutionRisk {
		code, message = "upstream_error", "Upstream returned an unverified admission error"
	}
	MarkResponseCommitted(c)
	if c.Writer.Written() {
		writePreOutputResponsesFailedSSE(c, status, code, message)
	} else {
		c.JSON(status, gin.H{"error": gin.H{"type": code, "message": message}})
	}
	return errors.New("upstream admission unavailable")
}

// Admission hints carry no history and cannot select another account by
// themselves. Only a fresh, portable user turn may ask the scheduler to
// reconsider its preference; the normal admission and binding checks remain.
func openAIAdmissionHintScope(ctx context.Context, c *gin.Context, body []byte) string {
	if c == nil || getAPIKeyIDFromContext(c) < 1 || c.GetHeader("X-Codex-Turn-State") != "" {
		return ""
	}
	session := explicitOpenAIRequestSessionID(c, body)
	if session == "" || openAISSEHistoryProtected(ctx) {
		return ""
	}
	model := gjson.GetBytes(body, "model").String()
	if a := openAIAgentRecoveryFromContext(ctx); a != nil && a.model != "" {
		model = a.model
	}
	if model == "" {
		return ""
	}
	route := sha256.Sum256([]byte("admission-hint-v1:" + model))
	return openAISSEScopes(c, route, session, false)[0]
}

func (s *OpenAIGatewayService) RecheckOpenAIAdmissionPreference(ctx context.Context, c *gin.Context, body []byte) bool {
	if s == nil || c == nil || c.Request == nil || c.Request.URL == nil || !strings.HasSuffix(strings.TrimSuffix(c.Request.URL.Path, "/"), "/responses") || s.openAILegacyCompatibility() || isControlledExperiment(ctx) || isOpenAICompatMessagesBridgeContext(c) || isOpenAINativeCompactionV2(c) {
		return false
	}
	p := s.streamRecoveryBudget(ctx, c).settings
	if !p.AdmissionEnabled || !p.AdmissionFailoverEnabled {
		return false
	}
	scope := openAIAdmissionHintScope(ctx, c, body)
	// Avoid traversing large request bodies on an ordinary cache miss.
	return scope != "" && takeOpenAISSESuspect(ctx, s.getOpenAIWSStateStore(), scope, scope) &&
		openAIAdmissionReplaySafe(ctx, body) && !openAIWSHandshakeHasOpaqueResource(gjson.ParseBytes(body), 0)
}
