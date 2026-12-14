package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

// AnthropicStreamAudit belongs to the admin procurement snapshot. Observed is
// evidence from the wire, NOT a second charge or proof of a supplier debit.
// UsageLog's counters and costs continue to describe the customer bill.
type AnthropicStreamAudit struct {
	Status            string                   `json:"status"`
	NeedsReview       bool                     `json:"needs_review"`
	DisconnectReason  string                   `json:"disconnect_reason,omitempty"`
	DisconnectedAt    *time.Time               `json:"disconnected_at,omitempty"`
	DrainMS           int64                    `json:"drain_ms"`
	EndReason         string                   `json:"end_reason"`
	UpstreamRequestID string                   `json:"upstream_request_id,omitempty"`
	UpstreamUsageID   string                   `json:"upstream_usage_id,omitempty"`
	BeforeDisconnect  *AnthropicStreamSnapshot `json:"before_disconnect,omitempty"`
	Observed          AnthropicStreamSnapshot  `json:"observed"`
}

func ordinaryClaudeStream(account *Account, model string) bool {
	return account != nil && account.Type == AccountTypeAPIKey && account.Platform == PlatformAnthropic &&
		account.gatewayProtocolSource == nil && !account.IsAnthropicAPIKeyPassthroughEnabled() &&
		strings.Contains(strings.ToLower(model), "claude")
}

type anthropicDrainPolicyKey struct{}

func (s *GatewayService) streamDrainPolicy(ctx context.Context) *config.GatewayConfig {
	if p, ok := ctx.Value(anthropicDrainPolicyKey{}).(*config.GatewayConfig); ok {
		return p
	}
	if s == nil {
		return nil
	}
	if s.settingService != nil && s.settingService.settingRepo != nil {
		return s.settingService.anthropicDrainPolicy(ctx)
	}
	if s.cfg == nil {
		return nil
	}
	return &s.cfg.Gateway
}

// PrepareAnthropicStreamDrain pins one policy before user admission, including
// when disabled. An admin save while queuing must not detach a request that
// was admitted without the corresponding slot and reservation protections.
func (s *GatewayService) PrepareAnthropicStreamDrain(ctx context.Context) (context.Context, bool) {
	policy := s.streamDrainPolicy(ctx)
	if policy == nil {
		return ctx, false
	}
	ctx = context.WithValue(ctx, anthropicDrainPolicyKey{}, policy)
	if !policy.AnthropicDisconnectDrainEnabled {
		return ctx, false
	}
	var ttl time.Duration
	if s.cfg != nil {
		ttl = time.Duration(s.cfg.Gateway.ConcurrencySlotTTLMinutes) * time.Minute
	}
	return WithAnthropicDrainSlots(ctx, ttl), true
}

func (s *GatewayService) AnthropicStreamDrainTimeout(ctx context.Context, account *Account, model string) time.Duration {
	if !ordinaryClaudeStream(account, model) {
		return 0
	}
	return s.streamDrainPolicy(ctx).AnthropicDisconnectDrainTimeout(account.ID)
}

type anthropicDrainKey struct{}

var errAnthropicDrainTimeout = errors.New("deadline exceeded during Claude disconnect drain")

// One budget per Forward, including header waits. The original request remains
// cancellable for admission, retries and routing. Only the HTTP round trip and
// the already accepted body's reader inherit upstream.
type anthropicDrain struct {
	upstream                context.Context
	cancel                  context.CancelCauseFunc
	release                 context.CancelFunc
	stopRequest, stopClient func() bool
	mu                      sync.Mutex
	timer                   *time.Timer
	closed                  bool
	timeout                 time.Duration
	started                 time.Time
	reason                  string
	disconnected            chan struct{}
	watch                   func()
	// Only the forwarding goroutine accesses the optional tool recovery prefix.
	held *AnthropicStreamSnapshot
}

func (s *GatewayService) newAnthropicDrain(ctx, client context.Context, id int64, timeout time.Duration) *anthropicDrain {
	control, release := s.anthropicDrainUpstreamContext(ctx, id)
	upstream, cancel := context.WithCancelCause(control)
	d := &anthropicDrain{upstream: upstream, cancel: cancel, release: release, timeout: timeout,
		disconnected: make(chan struct{}), watch: func() { s.watchAnthropicDrainAccount(control, id) }}
	start := func() { d.begin("client_context") }
	d.stopRequest = context.AfterFunc(ctx, start)
	d.stopClient = context.AfterFunc(client, start)
	return d
}

func (d *anthropicDrain) begin(reason string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || !d.started.IsZero() {
		return
	}
	d.started = time.Now()
	d.reason = reason
	d.timer = time.AfterFunc(d.timeout, func() { d.cancel(errAnthropicDrainTimeout) })
	d.watch()
	close(d.disconnected)
}

func (d *anthropicDrain) close() {
	d.stopRequest()
	d.stopClient()
	d.mu.Lock()
	d.closed = true
	if d.timer != nil {
		d.timer.Stop()
	}
	d.mu.Unlock()
	d.cancel(context.Canceled)
	d.release()
}

func (d *anthropicDrain) stopped() string {
	switch cause := context.Cause(d.upstream); {
	case errors.Is(cause, errAnthropicDrainTimeout):
		return "drain_timeout"
	case errors.Is(cause, ErrAPIKeySlotLeaseLost):
		return "api_key_lease_lost"
	case errors.Is(cause, ErrAnthropicDrainLeaseLost):
		return "lease_lost"
	case errors.Is(cause, ErrAnthropicDrainShutdown):
		return "shutdown"
	case errors.Is(cause, ErrAnthropicDrainAccountDisabled):
		return "account_disabled"
	case errors.Is(cause, ErrAnthropicDrainCapacity):
		return "capacity"
	case cause != nil:
		return "forced_cancel"
	}
	return ""
}

// A disconnect may race the next queued line. Do not start a second scanner or
// discard the prefix of a partially received frame. No output transformation,
// tool recovery, generated-content buffering or downstream I/O happens here.
type anthropicScanEvent struct {
	line string
	err  error
}

func (d *anthropicDrain) read(meter *anthropicStreamMeter, pending []string, queued *anthropicScanEvent, events <-chan anthropicScanEvent, limit int) string {
	var frame anthropicSSEFrameAssembler
	var decoder anthropicCompatStream
	for _, line := range pending {
		if _, _, _, err := frame.line(line, limit); err != nil {
			return "frame_limit"
		}
	}
	for {
		if end := d.stopped(); end != "" {
			return end
		}
		var ev anthropicScanEvent
		ok := true
		if queued != nil {
			ev = *queued
			queued = nil
		} else {
			select {
			case <-d.upstream.Done():
				return d.stopped()
			case ev, ok = <-events:
			}
		}
		if ev.err != nil {
			if errors.Is(ev.err, errAnthropicSSEFrameTooLarge) {
				return "frame_limit"
			}
			if end := d.stopped(); end != "" {
				return end
			}
			return "upstream_read_error"
		}
		name, data, ready, err := frame.line(ev.line, limit)
		if err != nil {
			return "frame_limit"
		}
		if ready {
			event, known := decoder.decodeFrame(name, data)
			if decoder.protocolFailure != "" {
				meter.observe(name, data)
				meter.observed.Invalid = true
				return "protocol_error"
			}
			if known {
				switch event.Type {
				case "error":
					return "upstream_error"
				case "message_start", "message_delta", "message_stop":
					meter.observe(event.Type, data)
					if meter.snapshot().Final {
						return "final_usage"
					}
					if event.Type == "message_stop" {
						return "message_stop"
					}
				}
			}
		}
		if !ok {
			return "upstream_eof"
		}
	}
}

func streamAuditIDs(account *Account, h http.Header) *AnthropicStreamAudit {
	a := &AnthropicStreamAudit{}
	if id := h.Get("X-Request-Id"); ProviderProfitRequestIDUsable(id) {
		a.UpstreamRequestID = id
	}
	name := UpstreamRequestIDHeaderName(account)
	if isSensitiveKey(name) {
		return a
	}
	if id := usageUpstreamRequestIDPtr(account, h, false); id != nil && ProviderProfitRequestIDUsable(*id) {
		a.UpstreamUsageID = *id
	}
	return a
}

func (a *AnthropicStreamAudit) log(ctx context.Context, accountID int64, model, event string, fields ...zap.Field) {
	requestID, _ := ctx.Value(ctxkey.RequestID).(string)
	clientID, _ := ctx.Value(ctxkey.ClientRequestID).(string)
	fields = append(fields, zap.String("component", "gateway.billing.audit"), zap.String("platform", PlatformAnthropic),
		zap.String("request_id", requestID), zap.String("client_request_id", clientID),
		zap.Int64("account_id", accountID), zap.String("model", model),
		zap.String("upstream_request_id", a.UpstreamRequestID), zap.String("upstream_usage_id", a.UpstreamUsageID),
		zap.String("disconnect_reason", a.DisconnectReason), zap.Timep("disconnected_at", a.DisconnectedAt),
		zap.String("end_reason", a.EndReason), zap.String("usage_status", a.Status),
		zap.Int64("drain_ms", a.DrainMS), zap.Bool("timed_out", a.Status == "timeout"),
		zap.Bool("final_usage", a.Observed.Final), zap.Bool("needs_review", a.NeedsReview),
		zap.Any("before_disconnect", a.BeforeDisconnect), zap.Any("observed_usage", a.Observed))
	if event == "gateway.disconnect_usage_unsettled" || event == "gateway.disconnect_drain_timeout" || event == "gateway.disconnect_usage_partial" {
		logger.L().Warn(event, fields...)
		return
	}
	logger.L().Info(event, fields...)
}

func (a *AnthropicStreamAudit) finish(ctx context.Context, accountID int64, model string, observed AnthropicStreamSnapshot, end string, draining bool) {
	a.EndReason = end
	a.Observed = observed
	a.NeedsReview = !observed.Final
	a.Status = "interrupted"
	if a.BeforeDisconnect != nil {
		a.Status = "disconnected"
		if a.BeforeDisconnect.Usage != observed.Usage || !a.BeforeDisconnect.Any {
			a.NeedsReview = true
		}
		if observed.Final && !a.BeforeDisconnect.Final {
			a.Status = "recovered"
		}
		if draining {
			a.DrainMS = time.Since(*a.DisconnectedAt).Milliseconds()
		}
	}
	if !observed.Final && (a.BeforeDisconnect != nil || end == "message_stop") {
		a.Status = "partial"
	}
	if end == "drain_timeout" {
		a.Status = "timeout"
		a.log(ctx, accountID, model, "gateway.disconnect_drain_timeout")
	} else if draining {
		a.log(ctx, accountID, model, "gateway.disconnect_drain_completed")
	}
	if !observed.Final {
		a.log(ctx, accountID, model, "gateway.disconnect_usage_partial")
	}
	if a.NeedsReview {
		a.log(ctx, accountID, model, "gateway.disconnect_usage_unsettled")
	}
}

func (r *streamingResult) unavailable() bool {
	if r.audit == nil {
		return false
	}
	s := r.audit.Observed
	if r.audit.BeforeDisconnect != nil {
		s = *r.audit.BeforeDisconnect
	}
	// An all-zero start alone is inconclusive. A confirmed all-zero
	// terminal may validate it, without charging post-disconnect units.
	confirmedZero := r.audit.Observed.Final && !r.audit.Observed.Usage.hasObservedTokens()
	return !s.Any || (!s.Final && !s.Usage.hasObservedTokens() && !confirmedZero)
}

// Upstream acceptance is unknown when transport ends during the header wait.
// Never turn this into a retry, a zero-valued success or a second POST.
func (d *anthropicDrain) headerFailure(ctx context.Context, account *Account, resp *http.Response, model, mapped string, start time.Time) (*ForwardResult, error) {
	var headers http.Header
	if resp != nil {
		headers = resp.Header
	}
	a := streamAuditIDs(account, headers)
	end := d.stopped()
	if end == "" {
		end = "upstream_header_error"
	}
	if ctx.Err() != nil || d.upstream.Err() == nil || end == "drain_timeout" {
		d.begin("client_context")
		a.DisconnectReason = d.reason
		a.DisconnectedAt = &d.started
		a.BeforeDisconnect = &AnthropicStreamSnapshot{}
		a.log(ctx, account.ID, model, "gateway.client_disconnected")
	}
	a.finish(ctx, account.ID, model, AnthropicStreamSnapshot{}, end, a.BeforeDisconnect != nil)
	r := &ForwardResult{Model: model, UpstreamModel: mapped, RequestID: a.UpstreamRequestID, UpstreamHeaders: headers,
		Stream: true, ClientDisconnect: a.BeforeDisconnect != nil, UsageUnavailable: true, AnthropicStream: a, Duration: time.Since(start)}
	if err := context.Cause(d.upstream); err != nil {
		return r, err
	}
	return r, context.Canceled
}
