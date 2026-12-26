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
	settings         OpenAISSERecoverySettings
	scopes           []string
	route            [32]byte
	checked, retried bool
	diagnostic       OpenAISSERecoveryDiagnostic
}

func (s *OpenAIGatewayService) newSSERecovery(ctx context.Context, c *gin.Context, account *Account, body []byte, stream bool) *openAISSERecovery {
	if !stream || !account.IsOpenAI() || c == nil || c.Request == nil || c.Request.URL == nil ||
		!strings.HasSuffix(strings.TrimSuffix(c.Request.URL.Path, "/"), "/responses") ||
		GetOpenAIClientTransport(c) == OpenAIClientTransportWS || isOpenAICompatMessagesBridgeContext(c) ||
		s.openAILegacyCompatibility() || isControlledExperiment(ctx) || account.IsOpenAIPassthroughEnabled() ||
		account.IsCopilotSDKEnabled() || account.IsSIWCEnabled() || isOpenAINativeCompactionV2(c) ||
		(!bytes.Contains(body, []byte(`"encrypted_content"`)) && !bytes.Contains(body, []byte(`\u`))) {
		return nil
	}
	return &openAISSERecovery{settings: s.settingService.GetOpenAISSERecoverySettings(ctx)}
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
	if r == nil || !r.settings.Enabled {
		return nil, nil
	}
	route := openAISSEAccountRoute(account, req, model)
	if r.checked {
		if route != r.route && (r.retried || r.diagnostic.FilteredItems > 0) {
			r.diagnostic.Decision, r.diagnostic.Reason = "failed", "route_changed"
			setOpenAISSERecoveryDiagnostic(c, &r.diagnostic)
			return nil, openAIAgentRecoveryError("wire_changed")
		}
		if route == r.route {
			return nil, nil
		}
	}
	r.checked, r.route = true, route
	if !r.settings.NextTurnEnabled || openAISSEHistoryProtected(ctx) {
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
	invalid := getOpenAISSERejectedDigests(ctx, s.getOpenAIWSStateStore(), r.scopes)
	if !openAIRawPayloadHasInvalidEncryptedContent(body, invalid) {
		return nil, nil
	}
	allowed := openAISSEEligibleCachedDigests(body, invalid)
	clean, n, err := stripOpenAIInvalidEncryptedContentRaw(body, allowed)
	if err != nil || n == 0 || !openAISSEUsableInput(clean) {
		return nil, nil
	}
	r.diagnostic = OpenAISSERecoveryDiagnostic{Decision: "filtered", Reason: "next_turn", FilteredItems: n}
	setOpenAISSERecoveryDiagnostic(c, &r.diagnostic)
	return clean, nil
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
	if digest == "" || len(r.scopes) == 0 || !r.settings.NextTurnEnabled || !r.settings.Enabled || openAISSEHistoryProtected(ctx) {
		return false
	}
	scopes := r.scopes
	if !share {
		scopes = scopes[:1]
	}
	return markOpenAISSERejectedDigests(ctx, s.getOpenAIWSStateStore(), scopes, []string{digest}, time.Duration(r.settings.TTLHours)*time.Hour)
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
	*d = OpenAISSERecoveryDiagnostic{
		Decision: "skipped", Event: event, OutputStarted: output, ExecutionRisk: risk, HasUsage: used,
		HeartbeatOnly: c.Writer.Written() && OpenAICompactKeepaliveAdjustedWrittenSize(c) < 0,
		FilteredItems: d.FilteredItems, RetryScheduled: r.retried,
	}
	defer func() { setOpenAISSERecoveryDiagnostic(c, d) }()
	if !r.settings.Enabled {
		d.Decision, d.Reason = "disabled", "disabled"
		return nil
	}
	if openAISSEHistoryProtected(ctx) {
		d.Reason = "protected_history"
		return nil
	}
	digest, share, reason := locateOpenAISSERejection(p.body, data)
	d.NextTurnRecorded = r.remember(ctx, s, digest, share)
	if d.NextTurnRecorded {
		d.Decision = "remembered"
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
	case !p.retryAllowed || r.retried:
		d.Reason = "retry_exhausted"
	case digest != "" && !r.settings.PreciseEnabled:
		d.Reason = "precise_disabled"
	case reason == "ambiguous_history" && !r.settings.LossyEnabled:
		d.Reason = "lossy_disabled"
	case digest == "" && reason != "ambiguous_history":
		d.Reason = "unmatched"
		if reason == "invalid_rejection" {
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
	if r == nil || !r.settings.Enabled || r.retried || attempts != 1 || ctx.Err() != nil ||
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
		clean, n, err = stripOpenAIInvalidEncryptedContentRaw(body, map[string]struct{}{signal.digest: {}})
		if err != nil || n != 1 || !openAISSEUsableInput(clean) {
			return ctx, body, false
		}
		d.Decision = "retry_precise"
		d.FilteredItems += n
	}
	APIKeyGroupFailoverFromContext(ctx).Close()
	r.retried, d.RetryScheduled = true, true
	setOpenAISSERecoveryDiagnostic(c, d)
	return ctx, clean, true
}
