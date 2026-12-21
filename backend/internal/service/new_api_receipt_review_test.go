package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

const (
	firstOrder = "2026010203040512345678901234567AbCdEfGh"
	finalOrder = "2026010203040612345678901234567AbCdEfGh"
	otherOrder = "2026010203040712345678901234567AbCdEfGh"
	newerOrder = "2026010203040812345678901234567AbCdEfGh"
)

type reviewStoreStub struct {
	UsageBillingRepository
	DurableUsageBillingRepository
	jobs   []NewAPIReceiptJob
	direct int
}

func (s *reviewStoreStub) StageUsageBilling(_ context.Context, cmd *UsageBillingCommand, u *UsageLog) error {
	s.jobs = append(s.jobs, NewAPIReceiptJob{Event: UsageBillingEvent{Command: *cmd, Usage: *u}})
	return nil
}
func (s *reviewStoreStub) ApplyUsage(_ context.Context, _ *UsageBillingCommand, _ *UsageLog) (*UsageBillingRecovery, error) {
	s.direct++
	return &UsageBillingRecovery{}, nil
}
func (s *reviewStoreStub) ClaimNewAPIReviews(context.Context) ([]NewAPIReceiptJob, error) {
	return s.jobs, nil
}
func (s *reviewStoreStub) SaveNewAPIReviews(_ context.Context, j []NewAPIReceiptJob) error {
	s.jobs = j
	return nil
}

func observeBillingAttempt(t *testing.T, ctx context.Context, a *Account, path, id, body string, status int) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.GetCredential("base_url")+path, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+a.GetCredential("api_key"))
	h := http.Header{"Content-Type": {"text/event-stream"}, "X-New-Api-Version": {"v1"}}
	if id != "" {
		h.Set("X-Oneapi-Request-Id", id)
	}
	resp := &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: req}
	ObservePerRequestUpstream(req, a.ID)(resp)
	_, err = io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
}

func TestReceiptReviewBothBillingEntrypoints(t *testing.T) {
	for i, tc := range []struct{ platform, path, errBody string }{
		{PlatformOpenAI, "/v1/responses", "data: {\"error\":{\"message\":\"busy\"}}\n\ndata: [DONE]\n\n"},
		{PlatformOpenAI, "/v1/chat/completions", "data: {\"type\":\"error\"}\n\n"},
		{PlatformAnthropic, "/v1/messages", "event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"no resource\"}}\n\n"},
		{PlatformGemini, "/v1beta/models/anything:streamGenerateContent", "data: {\"error\":{\"status\":\"RESOURCE_EXHAUSTED\"}}\n\n"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			a := &Account{ID: int64(750 + i), Platform: tc.platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "secret", "base_url": fmt.Sprintf("https://a%d.example/tenant", i)}}
			cfg := &config.Config{}
			cfg.Default.RateMultiplier = 1
			settings := NewSettingService(&panelRateLimitSettingRepo{}, cfg)
			ctx := WithPerRequestObservation(t.Context(), settings)
			observeBillingAttempt(t, ctx, a, tc.path, firstOrder, "busy", 429)
			observeBillingAttempt(t, ctx, a, tc.path, finalOrder, tc.errBody, 200)
			RecordBillingBadGateway(ctx, 1)
			task := CopyPerRequestObservation(ctx, context.Background())
			price := 0.0675
			model := fmt.Sprintf("model-%d", i)
			g := &Group{ID: int64(41 + i), Platform: tc.platform, RateMultiplier: 1, Status: StatusActive, Hydrated: true, ModelPricing: []ChannelModelPricing{{Platform: tc.platform, Models: []string{model}, BillingMode: BillingModePerRequest, PerRequestPrice: &price}}}
			key := &APIKey{ID: 88, GroupID: &g.ID, Group: g, User: &User{ID: 9}}
			logs := &openAIRecordUsageLogRepoStub{inserted: true}
			store := &reviewStoreStub{}
			rates := NewBillingService(cfg, nil)
			resolver := NewModelPricingResolver(nil, rates)
			if tc.platform == PlatformOpenAI {
				s := newOpenAIRecordUsageServiceForTest(logs, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
				s.settingService = settings
				s.usageBillingRepo = store
				s.resolver = resolver
				result := &OpenAIForwardResult{RequestID: "request", Model: model, Stream: true}
				require.NoError(t, s.RecordUsage(task, &OpenAIRecordUsageInput{APIKey: key, User: key.User, Account: a, Result: result, ChatRetried: true, InboundEndpoint: tc.path, UpstreamEndpoint: tc.path}))
			} else {
				s := &GatewayService{cfg: cfg, billingService: rates, resolver: resolver, settingService: settings, usageLogRepo: logs, usageBillingRepo: store, billingCacheService: &BillingCacheService{}, deferredService: &DeferredService{}}
				result := &ForwardResult{RequestID: "request", Model: model, Stream: true}
				require.NoError(t, s.RecordUsage(task, &RecordUsageInput{APIKey: key, User: key.User, Account: a, Result: result, InboundEndpoint: tc.path, UpstreamEndpoint: tc.path}))
			}
			require.Zero(t, store.direct)
			require.Zero(t, logs.calls)
			require.Len(t, store.jobs, 1)
			event := store.jobs[0].Event
			require.Equal(t, price, event.Command.BalanceCost)
			require.Equal(t, NewAPIAccountFingerprint(a), event.Command.ReviewAccountFingerprint)
			audit := pendingReceiptAudit(&event.Usage)
			require.NotNil(t, audit)
			require.Len(t, audit.Attempts, 2)
			require.Equal(t, firstOrder, audit.Attempts[0].RequestID)
			require.Equal(t, finalOrder, audit.Attempts[1].RequestID)
		})
	}
}

func TestReceiptReviewRejectsIncompleteEvidence(t *testing.T) {
	for _, tc := range []string{"no 502", "missing first ID", "duplicate ID", "wrong key", "new account", "different path", "extra retry", "other error", "cancelled", "output", "tool", "first", "complete", "missing ID", "invalid SSE", "partial read", "websocket", "no store", "provider key rotated", "strict"} {
		t.Run(tc, func(t *testing.T) {
			ctx := WithPerRequestObservation(t.Context())
			a := &Account{ID: 21, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "k", "base_url": "https://api.example"}}
			in := perRequestZeroInput{account: a, review: true, retried: true}
			path, id, status := "/v1/responses", firstOrder, 429
			switch tc {
			case "missing first ID":
				id = ""
			case "duplicate ID":
				id = finalOrder
			case "wrong key":
				a.Credentials["api_key"] = "old"
			case "new account":
				a.ID = 20
			case "different path":
				path = "/v1/messages"
			case "other error":
				status = 503
			case "first":
				in.first = true
			case "cancelled":
				in.disconnected = true
			case "websocket":
				in.ws = true
			case "no store":
				in.review = false
			case "strict":
				perRequestObservationFrom(ctx).evidence.policy = &PerRequestZeroUsagePolicy{Mode: "verified_only"}
			}
			observeBillingAttempt(t, ctx, a, path, id, "busy", status)
			a.Credentials["api_key"] = "k"
			a.ID = 21
			body := "data: {\"error\":{\"code\":429}}\n\n"
			id = finalOrder
			switch tc {
			case "output":
				body = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n" + body
			case "tool":
				body = "data: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"function_call\",\"name\":\"run\"}}\n\n" + body
			case "complete":
				body += "data: {\"type\":\"response.completed\"}\n\n"
			case "invalid SSE":
				body = "data: {\n\n" + body
			case "missing ID":
				id = ""
			case "partial read":
				body = "data: {\"type\":\"response.created\"}\n\n"
			}
			observeBillingAttempt(t, ctx, a, "/v1/responses", id, body, 200)
			if tc == "partial read" {
				perRequestObservationFrom(ctx).evidence.eof = false
			}
			if tc == "provider key rotated" {
				a.Credentials["api_key"] = "new"
			}
			if tc == "extra retry" {
				RecordBillingBadGateway(ctx, 2)
			} else if tc != "no 502" {
				RecordBillingBadGateway(ctx, 1)
			}
			c := &CostBreakdown{BillingMode: "per_request", ActualCost: 1, TotalCost: 1}
			audit := (perRequestVerifier{}).apply(ctx, c, in)
			if audit != nil {
				require.NotEqual(t, receiptReviewPending, audit.Decision)
				require.False(t, audit.Waived)
			}
			require.Equal(t, 1., c.ActualCost)
		})
	}
}

func reviewJob(now int64) NewAPIReceiptJob {
	mode := "per_request"
	a := &PerRequestZeroUsageAudit{Decision: receiptReviewPending, Mode: "review_failed", Failure: "upstream_error", Source: "new_api", RequestID: finalOrder, StartedAt: now - 120, EndedAt: now - 40, Attempts: []NewAPIRequestAttempt{{firstOrder, now - 300, 429}, {finalOrder, now - 120, 200}}}
	return NewAPIReceiptJob{Event: UsageBillingEvent{Usage: UsageLog{AccountID: 1, BillingMode: &mode, ActualCost: 1, TotalCost: 1, ProcurementCostSnapshot: &ProcurementCostSnapshot{PerRequestZeroUsage: a}}, Command: UsageBillingCommand{ReviewAccountFingerprint: "one", BalanceCost: 1, APIKeyQuotaCost: 1, APIKeyRateLimitCost: 1, PlatformQuotaCost: 1, AccountQuotaCost: 1, RequestFingerprint: "original"}}}
}

func reviewPageBody(oldest, newest int64) string {
	return fmt.Sprintf(`{"success":true,"data":[{"request_id":%q,"created_at":%d,"type":2,"quota":8},{"request_id":%q,"created_at":%d,"type":2,"quota":1}]}`, newerOrder, newest, otherOrder, oldest)
}

func TestReceiptReviewTwoIndependentReads(t *testing.T) {
	now := time.Now().Unix()
	for _, tc := range []string{"twice", "only one", "first lookup failed", "second lookup failed", "retry charged", "late charge", "matching zero", "earliest not covered", "latest not covered", "same page", "too soon", "key changed", "empty page", "malformed", "duplicate field", "duplicate ID", "future dates", "null quota", "negative quota", "unsuccessful"} {
		t.Run(tc, func(t *testing.T) {
			j := reviewJob(now)
			p := parseReceiptPage([]byte(reviewPageBody(now-400, now-1)), now)
			require.NotNil(t, p)
			body := reviewPageBody(now-390, now+62)
			secondAt := now + 75
			hash := "one"
			switch tc {
			case "first lookup failed":
				p = nil
			case "second lookup failed":
				body = ""
			case "retry charged":
				p.ids[firstOrder] = true
			case "late charge":
				body = strings.Replace(body, otherOrder, finalOrder, 1)
			case "matching zero":
				p.ids[finalOrder] = false
			case "earliest not covered":
				body = reviewPageBody(now-200, now+60)
			case "latest not covered":
				p.window.Newest = now - 41
			case "same page":
				body = reviewPageBody(now-400, now-1)
			case "too soon":
				secondAt = now + 15
				body = reviewPageBody(now-390, now+10)
			case "key changed":
				hash = "two"
			case "empty page":
				body = `{"success":true,"data":[]}`
			case "malformed":
				body = body[:len(body)-1]
			case "duplicate field":
				body = strings.Replace(body, `"quota":8`, `"quota":8,"quota":0`, 1)
			case "duplicate ID":
				body = strings.Replace(body, otherOrder, newerOrder, 1)
			case "future dates":
				body = reviewPageBody(now-390, now+111)
			case "null quota":
				body = strings.Replace(body, `"quota":8`, `"quota":null`, 1)
			case "negative quota":
				body = strings.Replace(body, `"quota":8`, `"quota":-2`, 1)
			case "unsuccessful":
				body = strings.Replace(body, "true", "false", 1)
			}
			j.check(p, "one")
			if j.Review.State == "once" && tc != "only one" {
				j.check(parseReceiptPage([]byte(body), secondAt), hash)
			}
			j.Event.ResolveNewAPIReview(&j.Review)
			a := j.Event.Usage.ProcurementCostSnapshot.PerRequestZeroUsage
			require.Equal(t, tc == "twice", a.Waived)
			require.False(t, a.verified())
			c := j.Event.Command
			want := 1.
			if tc == "twice" {
				want = 0
				require.Equal(t, "missing_log_free", a.Decision)
				require.True(t, j.Event.Usage.SLAExcluded)
			}
			require.Equal(t, want, j.Event.Usage.ActualCost)
			for _, cost := range []float64{c.APIKeyQuotaCost, c.PlatformQuotaCost, c.APIKeyRateLimitCost, c.BalanceCost} {
				require.Equal(t, want, cost)
			}
			require.Equal(t, 1., c.AccountQuotaCost)
			require.Equal(t, "original", c.RequestFingerprint)
			if tc == "retry charged" || tc == "late charge" {
				require.Equal(t, "upstream_charged", a.Decision)
			}
		})
	}
}

type reviewAccountsStub struct {
	AccountRepository
	accounts []*Account
}

func (s reviewAccountsStub) GetByIDs(context.Context, []int64) ([]*Account, error) {
	return s.accounts, nil
}

type reviewHTTPStub struct {
	HTTPUpstream
	mu    sync.Mutex
	calls map[string]int
	body  string
}

func (s *reviewHTTPStub) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls[req.Method+" "+req.URL.String()+" "+req.Header.Get("Authorization")]++
	status := 200
	if req.URL.Host == "b.example" {
		status = 429
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(s.body))}, nil
}
func TestReceiptReviewBatchesWithoutCrossingCredentials(t *testing.T) {
	now := time.Now().Unix()
	up := &reviewHTTPStub{calls: make(map[string]int), body: reviewPageBody(now-400, now-2)}
	repo := &reviewStoreStub{}
	accounts := reviewAccountsStub{}
	for i, host := range []string{"a", "a", "b", "c"} {
		account := &Account{ID: int64(i + 1), Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://" + host + ".example/tenant/v1", "api_key": fmt.Sprint(i)}}
		accounts.accounts = append(accounts.accounts, account)
		for range 5 {
			j := reviewJob(now)
			j.Event.Command.AccountID = account.ID
			j.Event.Usage.AccountID = account.ID
			j.Event.Command.ReviewAccountFingerprint = NewAPIAccountFingerprint(account)
			repo.jobs = append(repo.jobs, j)
		}
		if host == "c" {
			account.Credentials["api_key"] = "rotated"
		}
	}
	s := &OpenAIGatewayService{accountRepo: accounts, httpUpstream: up}
	require.NoError(t, s.reviewReceiptBatch(t.Context(), repo))
	require.Equal(t, map[string]int{"GET https://a.example/tenant/api/log/token Bearer 0": 1, "GET https://a.example/tenant/api/log/token Bearer 1": 1, "GET https://b.example/tenant/api/log/token Bearer 2": 1}, up.calls)
	for i, j := range repo.jobs {
		require.Equal(t, []string{"once", "once", "rate_limited", "identity_changed"}[i/5], j.Review.State)
	}
}

func TestReceiptReviewWithoutEvidenceRetainsCharge(t *testing.T) {
	for _, tc := range []string{"no source", "cancelled", "no 502", "missing New API ID", "configured new api", "configured debit", "positive debit", "verified debit"} {
		t.Run(tc, func(t *testing.T) {
			site := "https://service.example"
			rule := FinalDebitHeaderRule{Site: site, RequestIDHeader: "X-Request-Id", DebitHeader: "X-Final-Amount"}
			p := &PerRequestZeroUsagePolicy{Mode: PerRequestZeroUsageModeReviewFailed}
			h := make(http.Header)
			switch tc {
			case "missing New API ID":
				h.Set("X-New-Api-Version", "1.0")
			case "configured new api":
				p.FinalReceiptSites = []string{site}
			case "configured debit", "positive debit", "verified debit":
				p.FinalDebitHeaders = []FinalDebitHeaderRule{rule}
				h.Set(rule.RequestIDHeader, "provider-order-123456")
				if tc == "positive debit" {
					h.Set(rule.DebitHeader, "1")
				}
				if tc == "verified debit" {
					h.Set(rule.DebitHeader, "0")
				}
			}
			ctx := WithPerRequestObservation(t.Context())
			perRequestObservationFrom(ctx).evidence.policy = p
			a := &Account{ID: 33, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test", "base_url": site}}
			req, err := http.NewRequestWithContext(ctx, "POST", site+"/v1/messages", nil)
			require.NoError(t, err)
			resp := &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"failed"}}`))}
			ObservePerRequestUpstream(req, a.ID)(resp)
			_, err = io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			if tc != "no 502" {
				RecordBillingBadGateway(ctx, 0)
			}
			c := &CostBreakdown{BillingMode: "per_request", ActualCost: 1, TotalCost: 1}
			audit := (perRequestVerifier{}).apply(ctx, c, perRequestZeroInput{account: a, review: true, disconnected: tc == "cancelled"})
			if tc == "no source" {
				require.Equal(t, "no_receipt_source", audit.Decision)
				require.Equal(t, 1., c.ActualCost)
			}
			require.Equal(t, tc == "verified debit", audit.Waived)
			require.Equal(t, tc == "verified debit", audit.verified())
			require.Equal(t, audit.Waived, c.ActualCost == 0)
			require.Equal(t, audit.verified(), c.TotalCost == 0)
		})
	}
}

func TestReceiptReviewTrustedZeroAndOtherFunding(t *testing.T) {
	now := time.Now().Unix()
	j := reviewJob(now)
	u := &j.Event.Usage
	u.Model = "test"
	path := "/v1/responses"
	u.UpstreamEndpoint = &path
	a := u.ProcurementCostSnapshot.PerRequestZeroUsage
	a.TrustedReceipt = true
	a.Attempts = a.Attempts[1:]
	row := fmt.Sprintf(`{"success":true,"data":[{"request_id":%q,"model_name":"test","is_stream":false,"created_at":%d,"use_time":80,"prompt_tokens":0,"completion_tokens":0,"type":2,"quota":0,"content":%q,"other":"{\"billing_source\":\"wallet\",\"request_path\":\"/v1/responses\"}"}]}`, finalOrder, now-40, newAPINoChargeMessage)
	j.check(parseReceiptPage([]byte(row), now), "one")
	j.Event.ResolveNewAPIReview(&j.Review)
	require.True(t, a.verified())
	require.Zero(t, j.Event.Command.AccountQuotaCost)
	require.Zero(t, u.TotalCost)
	for _, kind := range []string{"subscription", "agent", "team"} {
		j = reviewJob(now)
		c := &j.Event.Command
		switch kind {
		case "subscription":
			c.BalanceCost = 0
			c.SubscriptionCost = 1
			c.SubscriptionID = new(int64)
		case "agent":
			c.AgentPricing = &AgentBillingSnapshot{PurchaseAmount: 0.6, CommissionAmount: 0.4, CustomerCost: 1, BaseCost: 1}
		case "team":
			c.TeamID = new(int64)
		}
		j.check(parseReceiptPage([]byte(reviewPageBody(now-400, now-1)), now), "one")
		j.check(parseReceiptPage([]byte(reviewPageBody(now-390, now+60)), now+75), "one")
		j.Event.ResolveNewAPIReview(&j.Review)
		require.True(t, j.Event.Usage.ProcurementCostSnapshot.PerRequestZeroUsage.Waived)
		require.Zero(t, c.BalanceCost)
		require.Zero(t, c.SubscriptionCost)
		require.Equal(t, 1., c.AccountQuotaCost)
		if c.AgentPricing != nil {
			require.Zero(t, c.AgentPricing.CommissionAmount)
			require.Zero(t, c.AgentPricing.CustomerCost)
			require.Zero(t, c.AgentPricing.PurchaseAmount)
		}
	}
}
