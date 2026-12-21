package service

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// One observation per inbound HTTP request. Parsing stays with the upstream
// reader; asynchronous billing receives flags only, never a body or API key.
type perRequestObservationKey struct{}
type perRequestObservation struct {
	mu       sync.Mutex
	settings *SettingService
	evidence perRequestEvidence
}

type perRequestEvidence struct {
	attempts                                               int
	accountID                                              int64
	started, ended                                         time.Time
	stream, output, tool, failed, uncertain, complete, eof bool
	requestID, endpoint                                    string
	credential                                             [32]byte
	headers, trailers                                      http.Header
	policy                                                 *PerRequestZeroUsagePolicy
	// Only prior, authenticated 429s on the same account can precede a
	// missing-log review. A gap cannot be repaired using the last request ID.
	rejections         []NewAPIRequestAttempt
	status             int
	badGatewayAttempts int
	newAPI             bool
}

func WithPerRequestObservation(ctx context.Context, settings ...*SettingService) context.Context {
	o := &perRequestObservation{}
	if len(settings) > 0 {
		o.settings = settings[0]
	}
	return context.WithValue(ctx, perRequestObservationKey{}, o)
}

func perRequestObservationFrom(ctx context.Context) *perRequestObservation {
	if ctx == nil {
		return nil
	}
	o, _ := ctx.Value(perRequestObservationKey{}).(*perRequestObservation)
	return o
}

// CopyPerRequestObservation snapshots the exchange before the request context
// is released, so a retry or later background work cannot change its decision.
func CopyPerRequestObservation(parent, base context.Context) context.Context {
	if o := perRequestObservationFrom(parent); o != nil {
		o.mu.Lock()
		e := o.evidence
		o.mu.Unlock()
		return context.WithValue(base, perRequestObservationKey{}, &perRequestObservation{evidence: e})
	}
	return base
}

func perRequestEvidenceFrom(ctx context.Context) perRequestEvidence {
	o := perRequestObservationFrom(ctx)
	if o == nil {
		return perRequestEvidence{}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.evidence
}

// ObservePerRequestUpstream is called once per submitted HTTP attempt, after
// transport selection. Never infer a retry-free request from just the last ID.
func ObservePerRequestUpstream(req *http.Request, accountID int64) func(*http.Response) {
	if req == nil || req.Method != http.MethodPost {
		return nil
	}
	o := perRequestObservationFrom(req.Context())
	if o == nil {
		return nil
	}
	o.mu.Lock()
	prev := o.evidence
	if prev.policy == nil && o.settings != nil {
		// Snapshot once at the first authenticated dispatch. In-flight
		// requests must never adopt a more permissive rule midway through.
		policy := o.settings.GetPerRequestZeroUsagePolicy(req.Context())
		prev.policy = &policy
	}
	attempt := prev.attempts + 1
	o.evidence = perRequestEvidence{attempts: attempt, accountID: accountID, started: time.Now(), output: prev.output, tool: prev.tool, policy: prev.policy}
	if accountID > 0 && prev.accountID == accountID && prev.status == http.StatusTooManyRequests &&
		req.URL != nil && prev.endpoint == req.URL.Scheme+"://"+req.URL.Host+req.URL.EscapedPath() && prev.requestID != "" && prev.attempts == len(prev.rejections)+1 &&
		prev.attempts <= maxReceiptRetries && prev.credential == sha256.Sum256([]byte(upstreamReceiptKey(req.Header))) {
		o.evidence.rejections = append(prev.rejections, NewAPIRequestAttempt{
			RequestID: prev.requestID, StartedAt: prev.started.Unix(), Status: prev.status,
		})
	}
	o.mu.Unlock()
	return func(resp *http.Response) {
		if resp == nil || resp.Body == nil {
			return
		}
		rejected := resp.StatusCode == http.StatusTooManyRequests
		if !rejected && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
			return
		}
		id := newAPIResponseID(resp.Header)
		stream := strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
		o.mu.Lock()
		defer o.mu.Unlock()
		e := &o.evidence
		if e.attempts != attempt {
			return
		}
		e.stream = stream
		e.status = resp.StatusCode
		e.newAPI = len(resp.Header.Values("X-New-Api-Version")) > 0 || len(resp.Header.Values("X-Oneapi-Request-Id")) > 0
		if req.URL != nil && req.URL.Scheme == "https" && req.URL.User == nil && (req.Host == "" || strings.EqualFold(req.Host, req.URL.Host)) &&
			(resp.Request == nil || (resp.Request.Response == nil && resp.Request.URL != nil && resp.Request.URL.String() == req.URL.String())) {
			e.endpoint = req.URL.Scheme + "://" + req.URL.Host + req.URL.EscapedPath()
			e.headers = receiptHeaders(resp.Header, req.Header, e.policy)
			key := upstreamReceiptKey(req.Header)
			if id != "" && key != "" && len(req.Header.Values("X-Oneapi-Request-Id")) == 0 {
				e.credential = sha256.Sum256([]byte(key))
				e.requestID = id
			}
		}
		if rejected {
			return
		}
		b := &perRequestObservedBody{ReadCloser: resp.Body, obs: o, attempt: attempt, stream: stream, resp: resp, sent: req.Header}
		b.parsed.inspectTools = e.policy != nil && e.policy.Mode == PerRequestZeroUsageModeAlwaysFree
		resp.Body = b
	}
}

// Keep only bounded candidate receipt values, never secrets or fields echoed
// from the outbound request. Duplicated values must stay ambiguous.
func receiptHeaders(source, sent http.Header, policy *PerRequestZeroUsagePolicy) http.Header {
	var out http.Header
	if policy == nil {
		return nil
	}
	for _, rule := range policy.FinalDebitHeaders {
		for _, name := range []string{rule.RequestIDHeader, rule.DebitHeader} {
			if len(sent.Values(name)) != 0 || len(source.Values(name)) == 0 {
				continue
			}
			if out == nil {
				out = make(http.Header)
			}
			out[name] = slices.Clone(source.Values(name))
		}
	}
	return out
}

// An ambiguous outbound credential must never authorize a billing query.
func upstreamReceiptKey(headers http.Header) string {
	var key string
	for _, name := range []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key"} {
		values := headers.Values(name)
		if len(values) == 0 {
			continue
		}
		if key != "" || len(values) != 1 {
			return ""
		}
		key = values[0]
		if name == "Authorization" {
			var ok bool
			if key, ok = strings.CutPrefix(key, "Bearer "); !ok {
				return ""
			}
		}
	}
	return key
}

type perRequestObservedBody struct {
	io.ReadCloser
	resp         *http.Response
	sent         http.Header
	obs          *perRequestObservation
	attempt      int
	stream, done bool
	parsed       perRequestOutput
}

func (b *perRequestObservedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.done {
		return n, err
	}
	if n > 0 {
		b.parsed.feed(p[:n], b.stream)
	}
	if err == io.EOF {
		b.parsed.finish(b.stream)
	}
	x := &b.parsed
	b.done = err != nil || x.stop()
	if n > 0 || b.done {
		b.obs.mu.Lock()
		e := &b.obs.evidence
		if e.attempts == b.attempt {
			e.output = e.output || x.output
			e.tool = e.tool || x.tool
			e.failed = x.failed
			e.complete = x.complete
			e.uncertain = x.uncertain
			e.eof = err == io.EOF
			if e.eof && e.endpoint != "" {
				e.trailers = receiptHeaders(b.resp.Trailer, b.sent, e.policy)
			}
			e.ended = time.Now()
		}
		b.obs.mu.Unlock()
	}
	return n, err
}

// RecordBillingBadGateway is called by the handler only after committing a 502.
// Keep the handler retry count independent from transport observations so a
// missing dispatch cannot be inferred to be a single successful lookup.
func RecordBillingBadGateway(ctx context.Context, retries int) {
	if o := perRequestObservationFrom(ctx); o != nil && retries >= 0 {
		o.mu.Lock()
		o.evidence.badGatewayAttempts = retries + 1
		o.mu.Unlock()
	}
}
