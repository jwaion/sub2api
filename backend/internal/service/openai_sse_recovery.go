package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// A policy snapshot belongs to a single native HTTP request. A replay may
// replace the body, never the admitted identity, route, or retry budget.
type openAISSERecovery struct {
	settings                              OpenAISSERecoverySettings
	budget                                *openAISSEBudget
	hasEncrypted, stripReasoningID        bool
	source                                []byte
	uncertainFrame, unexpectedEgress      bool
	suspectScope                          string
	firstEvent, commitEvent, commitReason string
	heartbeats                            int
	scopes                                []string
	route                                 [32]byte
	checked, retried                      bool
	diagnostic                            OpenAISSERecoveryDiagnostic
}

func openAINativeRecoveryRequest(ctx context.Context, c *gin.Context, account *Account, stream bool) bool {
	return stream && account != nil && account.IsOpenAI() && c != nil && c.Request != nil && c.Request.URL != nil &&
		strings.HasSuffix(strings.TrimSuffix(c.Request.URL.Path, "/"), "/responses") &&
		GetOpenAIClientTransport(c) != OpenAIClientTransportWS && !isOpenAICompatMessagesBridgeContext(c) &&
		!isControlledExperiment(ctx) && !account.IsOpenAIPassthroughEnabled() && !account.IsCopilotSDKEnabled() &&
		!account.IsSIWCEnabled() && !isOpenAINativeCompactionV2(c)
}

func openAISSEBodyHasEncrypted(body []byte) bool {
	return bytes.Contains(body, []byte(`"encrypted_content"`)) || bytes.Contains(body, []byte(`\u`))
}

func (s *OpenAIGatewayService) newSSERecovery(ctx context.Context, c *gin.Context, account *Account, body []byte, stream, preserveReasoningID bool) *openAISSERecovery {
	if !openAINativeRecoveryRequest(ctx, c, account, stream) || s.openAILegacyCompatibility() {
		return nil
	}
	b := s.streamRecoveryBudget(ctx, c)
	return &openAISSERecovery{settings: b.settings, budget: b, source: body, hasEncrypted: openAISSEBodyHasEncrypted(body), stripReasoningID: preserveReasoningID}
}

func (r *openAISSERecovery) observe(event string, output bool) {
	if r == nil {
		return
	}
	if r.firstEvent == "" {
		r.firstEvent = sanitizeOpenAISSERecoveryEvent(event)
		if event == "" {
			r.firstEvent = "unknown"
		}
	}
	if !output || r.commitReason != "" {
		return
	}
	r.commitEvent = sanitizeOpenAISSERecoveryEvent(event)
	switch {
	case strings.HasPrefix(event, "response.output_text."), strings.HasPrefix(event, "response.refusal."):
		r.commitReason = "text"
	case strings.HasPrefix(event, "response.reasoning"):
		r.commitReason = "reasoning"
	case strings.Contains(event, "image"), strings.Contains(event, "audio"):
		r.commitReason = "media"
	case strings.Contains(event, "_call"), strings.Contains(event, "tool"):
		r.commitReason = "tool"
	case strings.HasPrefix(event, "response.output_item."), strings.HasPrefix(event, "response.content_part."):
		r.commitReason = "other_output"
	default:
		r.commitReason = "unknown_event"
	}
}

func (r *openAISSERecovery) snapshot(c *gin.Context, kind, event string, output, risk, used bool) OpenAISSERecoveryDiagnostic {
	size := OpenAICompactKeepaliveAdjustedWrittenSize(c)
	reason := r.commitReason
	switch {
	case reason != "":
	case output && size == 0:
		reason = "headers_only"
	case output:
		reason = "writer_committed"
	case c.Writer.Written() && size < 0:
		reason = "heartbeat"
	default:
		reason = "none"
	}
	d := OpenAISSERecoveryDiagnostic{Kind: kind, Decision: "skipped", Event: event, OutputStarted: output, ExecutionRisk: risk, HasUsage: used,
		HeadersCommitted: c.Writer.Written(), FirstEvent: r.firstEvent, CommitEvent: r.commitEvent, CommitReason: reason, HeartbeatCount: r.heartbeats,
		OutputBytes: max(0, size), HeartbeatOnly: c.Writer.Written() && size < 0 && !output,
		FilteredItems: r.diagnostic.FilteredItems, RetryScheduled: r.retried}
	if r.budget != nil {
		d.Attempts = r.budget.sent
	}
	return d
}

func openAISSEHistoryProtected(ctx context.Context) bool {
	a := openAIAgentRecoveryFromContext(ctx)
	return OpenAIAgentRecoveryNoReplay(ctx) || (a != nil && (a.previousResponseID != "" || a.conflict ||
		a.lookupErr != nil || a.disallowLearning || a.mixedOwners || a.omittedHistory || a.omitted400History))
}

// Include actual outbound identity headers, not just the local account number.
// Only the digest of the entire scope leaves the process.
func openAISSEAccountRoute(account *Account, req *http.Request, model string) [32]byte {
	var proxyID int64
	if account.ProxyID != nil {
		proxyID = *account.ProxyID
	}
	var fallback [32]byte
	if route, ok := openAIRequestProxyFromContext(req.Context(), account.ID); ok {
		if route.lease != nil && route.lease.ProxyID > 0 {
			proxyID = route.lease.ProxyID
		} else {
			fallback = sha256.Sum256([]byte(route.proxy))
		}
	}
	return sha256.Sum256([]byte(fmt.Sprintf("%d:%x:%x:%q:%d:%d:%x", account.ID,
		openAIAgentRecoveryConfig(account, model), openAIAgentRecoveryWireDigest(req.URL.String(), req.Header, model),
		account.AuthConnectionID, account.AuthConnectionRevision, proxyID, fallback)))
}

func openAISSEScopes(c *gin.Context, route [32]byte, session string, cross bool) []string {
	if session == "" {
		return nil
	}
	kid, gid := getAPIKeyIDFromContext(c), getOpenAIGroupIDFromContext(c)
	uid := openAIReadableRecoveryUser(c, kid)
	if key := getAPIKeyFromContext(c); key != nil && uid == 0 {
		uid = key.UserID
	}
	base := fmt.Sprintf("sse:v1:%d:%d:%d:%x:", uid, gid, kid, route)
	hash := func(suffix string) string {
		sum := sha256.Sum256([]byte(base + suffix))
		return hex.EncodeToString(sum[:])
	}
	scopes := []string{hash("session:" + session)}
	if cross && uid > 0 && kid > 0 && gid > 0 {
		scopes = append(scopes, hash("account"))
	}
	return scopes
}

// Before the physical send, a cache hit causes a rebuild through the normal
// admission and signing path. Never patch a signed request in place.
func (r *openAISSERecovery) beforeSend(ctx context.Context, s *OpenAIGatewayService, c *gin.Context, account *Account, req *http.Request, body []byte, model string) ([]byte, error) {
	if r == nil || (!r.settings.AdmissionEnabled && (!r.settings.Enabled || !r.hasEncrypted)) {
		return nil, nil
	}
	route := openAISSEAccountRoute(account, req, model)
	if r.checked {
		if route != r.route && (r.retried || r.diagnostic.FilteredItems > 0 || (r.budget != nil && r.budget.same)) {
			r.diagnostic.Decision, r.diagnostic.Reason = "failed", "route_changed"
			setOpenAISSERecoveryDiagnostic(c, &r.diagnostic)
			return nil, openAIAgentRecoveryError("wire_changed")
		}
		if route == r.route {
			return nil, nil
		}
	}
	r.checked, r.route = true, route
	if !r.hasEncrypted || !r.settings.Enabled || !r.settings.NextTurnEnabled || openAISSEHistoryProtected(ctx) {
		return nil, nil
	}
	session := ""
	if a := openAIAgentRecoveryFromContext(ctx); a != nil {
		session = a.session
	}
	if session == "" {
		session = s.openAIWSLineageSessionHashFromContext(c, body)
	}
	r.scopes = openAISSEScopes(c, route, session, r.settings.CrossThreadEnabled)
	if len(r.scopes) == 0 {
		return nil, nil
	}
	// A suspect record requires an explicit session, not a fallback based only on the model.
	r.suspectScope = ""
	if r.settings.SuspectEnabled && explicitOpenAIRequestSessionID(c, r.source) != "" && getAPIKeyIDFromContext(c) > 0 {
		r.suspectScope = r.scopes[0]
	}
	invalid := getOpenAISSERejectedDigests(ctx, s.getOpenAIWSStateStore(), r.scopes)
	if !openAIRawPayloadHasInvalidEncryptedContent(body, invalid) {
		return r.consumeSuspect(ctx, s, c, body), nil
	}
	allowed := openAISSEEligibleCachedDigests(body, invalid)
	clean, n, err := stripOpenAIInvalidEncryptedContentRaw(body, allowed, r.stripReasoningID)
	if err != nil || n == 0 || !openAISSEUsableInput(clean) {
		return nil, nil
	}
	r.filtered(ctx, c, "filtered", "next_turn", n)
	return clean, nil
}

func (r *openAISSERecovery) filtered(ctx context.Context, c *gin.Context, decision, reason string, n int) {
	r.diagnostic = OpenAISSERecoveryDiagnostic{Kind: "encrypted", Decision: decision, Reason: reason, FilteredItems: n}
	if decision == "filtered_suspect" {
		r.diagnostic.RecordReason = "suspect_consumed"
	}
	if r.budget != nil {
		r.budget.filtered = true
	}
	APIKeyGroupFailoverFromContext(ctx).Close()
	setOpenAISSERecoveryDiagnostic(c, &r.diagnostic)
}

func (r *openAISSERecovery) consumeSuspect(ctx context.Context, s *OpenAIGatewayService, c *gin.Context, body []byte) []byte {
	if r.suspectScope == "" || !r.settings.RedactedEnabled || ctx.Err() != nil || c.Request.Context().Err() != nil {
		return nil
	}
	fp, n := r.suspectFingerprint(body, true)
	if fp == "" || n == 0 || (n == 1 && !r.settings.PreciseEnabled) || (n > 1 && !r.settings.LossyEnabled) {
		return nil
	}
	if !takeOpenAISSESuspect(ctx, s.getOpenAIWSStateStore(), r.suspectScope, fp) {
		return nil
	}
	clean, count, err := stripOpenAISSESuspectHistory(body, r.stripReasoningID)
	if err != nil || count != n || !openAISSEUsableInput(clean) {
		return nil
	}
	r.filtered(ctx, c, "filtered_suspect", "suspect_history", count)
	return clean
}

// Stripping a sole reasoning item may leave just an ID and an empty summary.
// Preserve the original request instead of submitting an empty turn.
func openAISSEUsableInput(body []byte) bool {
	for _, item := range gjson.GetBytes(body, "input").Array() {
		if item.Get("type").String() != "reasoning" || item.Get("encrypted_content").String() != "" ||
			openAI409ReadableText(item.Get("summary")) || openAI409ReadableText(item.Get("content")) {
			return true
		}
	}
	return false
}

// A tool announcement can precede its arguments. Even a failure terminal may
// carry a non-empty output array without any preceding delta.
func openAISSEExecutionRisk(payload []byte, kind string) bool {
	switch kind {
	case "response.output_item.added", "response.output_item.done":
		switch gjson.GetBytes(payload, "item.type").String() {
		case "message", "reasoning":
			return false
		default:
			return true
		}
	case "response.created", "response.queued", "response.in_progress", "response.metadata", "response.failed", "error":
		for _, key := range []string{"delta", "text", "content", "output_text", "arguments", "response.output_text", "response.content", "response.delta"} {
			if field := gjson.GetBytes(payload, key); field.Type != gjson.Null && field.String() != "" {
				return true
			}
		}
		if gjson.GetBytes(payload, "item").Type != gjson.Null || gjson.GetBytes(payload, "response.item").Type != gjson.Null {
			return true
		}
		for _, path := range []string{"response.output", "output", "response.tool_calls", "tool_calls"} {
			v := gjson.GetBytes(payload, path)
			if v.Type != gjson.Null && (!v.IsArray() || len(v.Array()) > 0) {
				return true
			}
		}
		return false
	default:
		return strings.Contains(kind, "_call") || strings.HasPrefix(kind, "response.tool_")
	}
}

// Do not infer zero spend from the normal billing parser picking one of
// two competing usage objects. Every meter must be absent or provably zero.
func openAISSEReportedUsage(payload []byte) bool {
	if !bytes.Contains(payload, []byte("usage")) && !bytes.Contains(payload, []byte(`\u`)) {
		return false
	}
	for _, path := range []string{"usage", "response.usage", "tool_usage", "response.tool_usage"} {
		u := gjson.GetBytes(payload, path)
		if u.Type != gjson.Null && (!u.IsObject() || !openAISSEZeroMeters(u, 0)) {
			return true
		}
	}
	return false
}

func openAISSEZeroMeters(v gjson.Result, depth int) bool {
	if depth > 16 {
		return false
	}
	switch v.Type {
	case gjson.Null:
		return true
	case gjson.Number:
		return v.Float() == 0
	case gjson.JSON:
		zero := true
		v.ForEach(func(_, child gjson.Result) bool {
			zero = openAISSEZeroMeters(child, depth+1)
			return zero
		})
		return zero
	}
	return false
}

func (r *openAISSERecovery) remember(ctx context.Context, s *OpenAIGatewayService, digest string, share bool) bool {
	if r.unexpectedEgress || digest == "" || len(r.scopes) == 0 || !r.settings.NextTurnEnabled || !r.settings.Enabled || openAISSEHistoryProtected(ctx) {
		return false
	}
	scopes := r.scopes
	if !share {
		scopes = scopes[:1]
	}
	return markOpenAISSERejectedDigests(ctx, s.getOpenAIWSStateStore(), scopes, []string{digest}, time.Duration(r.settings.TTLHours)*time.Hour)
}

func (r *openAISSERecovery) recordRejection(ctx context.Context, s *OpenAIGatewayService, body []byte, digest string, share bool, locator string) string {
	switch {
	case !r.settings.NextTurnEnabled:
		return "disabled"
	case len(r.scopes) == 0:
		return "no_session"
	case locator == "redacted_single" || locator == "redacted_ambiguous":
		// A redacted rejection is never evidence for the shared invalid digest cache.
		if !r.settings.SuspectEnabled {
			return "suspect_disabled"
		}
		if r.suspectScope == "" {
			return "no_session"
		}
		fp, n := r.suspectFingerprint(body, false)
		if fp == "" || n == 0 {
			return "no_digest"
		}
		if markOpenAISSESuspect(ctx, s.getOpenAIWSStateStore(), r.suspectScope, fp, time.Duration(r.settings.SuspectTTLMinutes)*time.Minute) {
			return "suspect_recorded"
		}
		return "not_recorded"
	case locator == "ambiguous_history":
		return "ambiguous_history"
	case digest == "":
		return "no_digest"
	case r.remember(ctx, s, digest, share):
		return "recorded"
	default:
		return "cache_unavailable"
	}
}

func (p openAIEncryptedContentRecoveryPolicy) reject(ctx context.Context, s *OpenAIGatewayService, c *gin.Context, data []byte, event string, output, risk, used, disconnected bool) *openAIEncryptedContentRecoverySignal {
	r := p.recovery
	if r == nil {
		return nil
	}
	if a := openAIAgentRecoveryFromContext(ctx); a != nil && (len(a.outputs) > 0 || (a.delivery != nil && len(a.delivery.keys) > 0)) {
		risk = true
	}
	d := &r.diagnostic
	*d = r.snapshot(c, "encrypted", event, output, risk, used)
	defer func() { setOpenAISSERecoveryDiagnostic(c, d) }()
	if !r.settings.Enabled {
		d.Decision, d.Reason, d.RecordReason = "disabled", "disabled", "disabled"
		return nil
	}
	if r.unexpectedEgress {
		d.Reason, d.RecordReason = "route_changed", "no_digest"
		return nil
	}
	if openAISSEHistoryProtected(ctx) {
		d.Reason, d.RecordReason = "protected_history", "protected_history"
		return nil
	}
	if r.uncertainFrame {
		d.Locator, d.RecordReason, d.Reason = "invalid_rejection", "no_digest", "invalid_rejection"
		if output {
			d.Reason = "output_started"
		}
		return nil
	}
	digest, share, reason := locateOpenAISSERejectionWithPolicy(p.body, data, r.settings.RedactedEnabled)
	if (reason == "redacted_single" || reason == "redacted_ambiguous") && !r.sameSuspectHistory(p.body) {
		digest, share, reason = "", false, "unsupported_history"
	}
	d.Locator = reason
	ambiguous := reason == "ambiguous_history" || reason == "redacted_ambiguous"
	// A weak diagnosis only authorizes a one-shot suggestion for a later
	// turn when this response cannot be replayed. A successful immediate
	// retry must not prime a second destructive rewrite.
	redacted := reason == "redacted_single" || reason == "redacted_ambiguous"
	if !redacted || (output && !risk && !used && !disconnected && !r.retried && d.FilteredItems == 0) {
		d.RecordReason = r.recordRejection(ctx, s, p.body, digest, share, reason)
		d.NextTurnRecorded = d.RecordReason == "recorded" || d.RecordReason == "suspect_recorded"
		if d.NextTurnRecorded {
			d.Decision = "remembered"
		}
	} else {
		d.RecordReason = "not_applicable"
	}
	switch {
	case disconnected || ctx.Err() != nil || c.Request.Context().Err() != nil || OpenAIHeaderWaitDisconnected(c):
		d.Reason = "disconnected"
	case used:
		d.Reason = "usage_observed"
	case risk:
		d.Reason = "execution_risk"
	case output:
		d.Reason = "output_started"
	case r.budget.exhausted():
		d.Reason = "shared_budget"
	case !p.retryAllowed || r.retried || (r.budget != nil && r.budget.encrypted):
		d.Reason = "retry_exhausted"
	case digest != "" && !r.settings.PreciseEnabled:
		d.Reason = "precise_disabled"
	case ambiguous && !r.settings.LossyEnabled:
		d.Reason = "lossy_disabled"
	case digest == "" && !ambiguous:
		d.Reason = "unmatched"
		if reason == "invalid_rejection" || reason == "redacted_disabled" {
			d.Reason = reason
		}
	default:
		d.Reason = "rejected_reasoning"
		if share {
			d.Reason = "matched_item"
		}
		if digest == "" {
			d.Reason = "ambiguous_history"
		}
		if redacted {
			d.Reason = "redacted_rejection"
		}
		return &openAIEncryptedContentRecoverySignal{payload: bytes.Clone(data), eventType: event, digest: digest, lossy: digest == ""}
	}
	return nil
}

// The 400 transformer already preserves tool pairs, summaries and ordering.
// For SSE never authorize a rewrite of an opaque assignment or tool result.
func openAISSEReadableHistory(body []byte) bool {
	for _, item := range gjson.GetBytes(body, "input").Array() {
		if item.Get("type").String() == "agent_message" {
			if !openAI409ReadableText(item.Get("content")) && !openAI409ReadableText(item.Get("summary")) {
				return false
			}
		}
	}
	return true
}

func (r *openAISSERecovery) prepareRetry(ctx context.Context, s *OpenAIGatewayService, c *gin.Context, account *Account, body []byte, signal *openAIEncryptedContentRecoverySignal, attempts int) (context.Context, []byte, bool) {
	if r == nil || !r.settings.Enabled || r.retried || r.budget.exhausted() || !r.budget.canRepairHistory(attempts) || ctx.Err() != nil ||
		c.Request.Context().Err() != nil || openAIStreamClientOutputStarted(c, false) ||
		IsResponseCommitted(c) || OpenAIHeaderWaitDisconnected(c) || openAISSEHistoryProtected(ctx) {
		return ctx, body, false
	}
	d := &r.diagnostic
	var clean []byte
	if signal.lossy {
		if !r.settings.LossyEnabled || !openAISSEReadableHistory(body) {
			return ctx, body, false
		}
		var applied bool
		ctx, clean, applied = s.prepareOpenAIHistoryRecovery(ctx, c, account, body, attempts, true)
		if !applied {
			return ctx, body, false
		}
		c.Request = c.Request.WithContext(ctx)
		d.Decision, d.Reason = "retry_lossy", "history_omitted"
	} else {
		if !r.settings.PreciseEnabled || signal.digest == "" {
			return ctx, body, false
		}
		var n int
		var err error
		clean, n, err = stripOpenAIInvalidEncryptedContentRaw(body, map[string]struct{}{signal.digest: {}}, r.stripReasoningID)
		if err != nil || n != 1 || !openAISSEUsableInput(clean) {
			return ctx, body, false
		}
		d.Decision = "retry_precise"
		if d.Locator == "redacted_single" {
			d.Decision = "retry_redacted"
		}
		d.FilteredItems += n
	}
	APIKeyGroupFailoverFromContext(ctx).Close()
	r.retried, d.RetryScheduled = true, true
	if r.budget != nil {
		r.budget.encrypted = true
	}
	setOpenAISSERecoveryDiagnostic(c, d)
	return ctx, clean, true
}
