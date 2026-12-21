package service

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
)

const (
	maxReceiptRetries    = 32
	receiptReviewPeriod  = 75 * time.Second
	receiptReviewPending = "review_pending"
)

type NewAPIRequestAttempt struct {
	RequestID string `json:"request_id"`
	StartedAt int64  `json:"started_at"`
	Status    int    `json:"status"`
}

// Only the boundaries of the two successful reads are retained. Neither the
// other customers' receipts nor the token are part of the usage record.
type NewAPIReceiptWindow struct {
	CheckedAt int64 `json:"checked_at"`
	Oldest    int64 `json:"oldest"`
	Newest    int64 `json:"newest"`
}

type NewAPIReceiptReview struct {
	State      string                `json:"state"`
	HTTPStatus int                   `json:"http_status,omitempty"`
	Windows    []NewAPIReceiptWindow `json:"windows,omitempty"`
}

type NewAPIReceiptJob struct {
	Key    UsageBillingEventKey
	Event  UsageBillingEvent
	Review NewAPIReceiptReview
}

type newAPIReviewStore interface {
	DurableUsageBillingRepository
	ClaimNewAPIReviews(context.Context) ([]NewAPIReceiptJob, error)
	SaveNewAPIReviews(context.Context, []NewAPIReceiptJob) error
}

func receiptReviewStore(billing UsageBillingRepository) newAPIReviewStore {
	if lanes, ok := billing.(*upstreamUsageBillingLanes); ok {
		billing = lanes.repo
	}
	store, _ := billing.(newAPIReviewStore)
	return store
}

func receiptAccount(a *Account) bool {
	return a != nil && a.ID > 0 && (a.Type == AccountTypeAPIKey || a.IsGateway()) && !a.IsShadow() && a.AuthConnectionID == "" && !a.OpenAIRequestProxyEnabled() &&
		canonicalFinalReceiptSite(a.GetCredential("base_url")) != "" && a.GetCredential("api_key") != ""
}

func (p PerRequestZeroUsagePolicy) usesDebitHeader(a *Account) bool {
	site := canonicalFinalReceiptSite(a.GetCredential("base_url"))
	return slices.ContainsFunc(p.FinalDebitHeaders, func(rule FinalDebitHeaderRule) bool { return rule.Site == site })
}

func (a *PerRequestZeroUsageAudit) prepareReview(in perRequestZeroInput, e perRequestEvidence, site string) {
	a.Source = "new_api"
	a.Decision = "incomplete_attempts"
	if !in.review || !receiptAccount(in.account) || e.status < 200 || e.status >= 300 || !strings.HasPrefix(e.endpoint, site+"/") ||
		e.accountID != in.account.ID || e.credential != sha256.Sum256([]byte(in.account.GetCredential("api_key"))) ||
		e.attempts != e.badGatewayAttempts || len(e.rejections) != e.attempts-1 || (in.retried && e.attempts == 1) {
		return
	}
	a.Attempts = append(slices.Clone(e.rejections), NewAPIRequestAttempt{RequestID: e.requestID, StartedAt: a.StartedAt, Status: e.status})
	if a.validAttempts() {
		a.Decision = receiptReviewPending
	}
}

func (a *PerRequestZeroUsageAudit) validAttempts() bool {
	if a == nil || len(a.Attempts) == 0 || len(a.Attempts) > maxReceiptRetries+1 || a.StartedAt <= 0 || a.EndedAt < a.StartedAt {
		return false
	}
	seen := make(map[string]bool, len(a.Attempts))
	var prev int64
	for i, attempt := range a.Attempts {
		id := attempt.RequestID
		if !newAPIRequestIDPattern.MatchString(id) || seen[id] || attempt.StartedAt <= 0 || attempt.StartedAt < prev {
			return false
		}
		seen[id] = true
		prev = attempt.StartedAt
		if i == len(a.Attempts)-1 {
			return attempt.Status >= 200 && attempt.Status < 300 && id == a.RequestID && prev == a.StartedAt
		}
		if attempt.Status != http.StatusTooManyRequests {
			return false
		}
	}
	return false
}

func pendingReceiptAudit(u *UsageLog) *PerRequestZeroUsageAudit {
	if u == nil || u.ProcurementCostSnapshot == nil {
		return nil
	}
	a := u.ProcurementCostSnapshot.PerRequestZeroUsage
	if a == nil || a.Decision != receiptReviewPending || a.Mode != PerRequestZeroUsageModeReviewFailed ||
		a.Failure == "" || a.Waived || !a.validAttempts() ||
		u.AccountID <= 0 || a.Source != "new_api" ||
		u.BillingMode == nil || *u.BillingMode != string(BillingModePerRequest) || u.FirstTokenMs != nil ||
		u.OpenAIWSMode || u.TotalTokens() != 0 || u.ImageCount != 0 || u.VideoCount != 0 ||
		u.ActualCost <= 0 {
		return nil
	}
	return a
}

type receiptPage struct {
	window   NewAPIReceiptWindow
	ids      map[string]bool
	zeroRows map[string]string
}

// Absence is usable only on a complete, well-formed, advancing consumption
// page. A sparse or truncated page cannot prove coverage past its boundaries.
func parseReceiptPage(body []byte, now int64) *receiptPage {
	if !gjson.ValidBytes(body) {
		return nil
	}
	root := gjson.ParseBytes(body)
	data := root.Get("data")
	if !root.IsObject() || hasDuplicateJSONObjectKeys(root) || root.Get("success").Type != gjson.True || !data.IsArray() {
		return nil
	}
	p := &receiptPage{window: NewAPIReceiptWindow{CheckedAt: now}, ids: make(map[string]bool), zeroRows: make(map[string]string)}
	valid := true
	data.ForEach(func(_, row gjson.Result) bool {
		created, err := strconv.ParseInt(row.Get("created_at").Raw, 10, 64)
		id := row.Get("request_id")
		quota, qerr := strconv.ParseInt(row.Get("quota").Raw, 10, 64)
		_, duplicate := p.ids[id.Str]
		if !row.IsObject() || hasDuplicateJSONObjectKeys(row) || id.Type != gjson.String || !newAPIRequestIDPattern.MatchString(id.Str) ||
			err != nil || created <= 0 || created > now+10 || qerr != nil || quota < 0 || row.Get("type").Raw != "2" || duplicate {
			valid = false
			return false
		}
		if len(p.ids) == 0 {
			p.window.Newest = created
		} else if created > p.window.Oldest {
			valid = false
			return false
		}
		p.window.Oldest = created
		p.ids[id.Str] = quota > 0
		if quota == 0 {
			p.zeroRows[id.Str] = row.Raw
		}
		return true
	})
	if !valid || len(p.ids) == 0 {
		return nil
	}
	return p
}

func (w NewAPIReceiptWindow) covers(a *PerRequestZeroUsageAudit) bool {
	return w.Oldest > 0 && w.Oldest <= a.Attempts[0].StartedAt-10 && w.Newest >= a.EndedAt+10 &&
		w.CheckedAt >= a.EndedAt+30 && w.Newest <= w.CheckedAt+10
}

func (r NewAPIReceiptReview) confirmedMissing(a *PerRequestZeroUsageAudit) bool {
	return len(r.Windows) == 2 && r.Windows[0].covers(a) && r.Windows[1].covers(a) &&
		r.Windows[1].CheckedAt-r.Windows[0].CheckedAt >= 60 && r.Windows[1].Newest > r.Windows[0].Newest
}

func (job *NewAPIReceiptJob) check(p *receiptPage, keyHash string) {
	r := &job.Review
	a := pendingReceiptAudit(&job.Event.Usage)
	if a == nil || keyHash == "" || job.Event.Command.ReviewAccountFingerprint != keyHash {
		r.State = "identity_changed"
		return
	}
	if p == nil {
		r.State = "lookup_failed"
		return
	}
	found := false
	for _, attempt := range a.Attempts {
		paid, ok := p.ids[attempt.RequestID]
		if paid {
			r.State = "charged"
			return
		}
		found = found || ok
	}
	if found {
		r.State = "receipt_present"
		// A trusted, explicit zero receipt is stronger evidence than absence.
		// Never use the last receipt alone after a retry.
		u := &job.Event.Usage
		if row := p.zeroRows[a.RequestID]; row != "" && len(a.Attempts) == 1 && a.TrustedReceipt && u.UpstreamEndpoint != nil {
			model := u.Model
			if u.UpstreamModel != nil {
				model = upstreamSentModel(model, *u.UpstreamModel)
			}
			if newAPIReceiptStatus([]byte(`{"success":true,"data":[`+row+`]}`), a.RequestID, model, *u.UpstreamEndpoint,
				time.Unix(a.StartedAt, 0), time.Unix(a.EndedAt, 0), u.Stream) == "reported_zero" {
				r.State = "verified_no_charge"
			}
		}
		return
	}
	if !p.window.covers(a) {
		r.State = "insufficient_coverage"
		return
	}
	r.Windows = append(r.Windows, p.window)
	switch {
	case len(r.Windows) == 1:
		r.State = "once"
	case r.confirmedMissing(a):
		r.State = "missing_twice"
	default:
		r.State = "stale_page"
	}
}

// ResolveNewAPIReview runs after validating the immutable staged identity,
// before either the single or batch monetary path. Preserve the fingerprint of
// the original quote and the supplier cost. Missing logs are not a zero receipt.
func (e *UsageBillingEvent) ResolveNewAPIReview(r *NewAPIReceiptReview) {
	c, u := &e.Command, &e.Usage
	a := pendingReceiptAudit(u)
	if a == nil || c.ReviewAccountFingerprint == "" || (c.BalanceCost != u.ActualCost && c.SubscriptionCost != u.ActualCost) {
		return
	}
	a.Decision = "unverified"
	a.Receipt = "unknown"
	a.Review = r
	if r != nil && (r.State == "checking" || r.State == "waiting" || r.State == "once") {
		r.State = "review_incomplete"
	}
	switch {
	case r != nil && r.State == "verified_no_charge" && a.TrustedReceipt && len(a.Attempts) == 1:
		a.Decision = "verified_no_charge"
		a.Receipt = "reported_zero"
		c.AccountQuotaCost = 0
		u.TotalCost, u.AccountStatsCost = 0, new(float64)
	case r != nil && r.State == "missing_twice" && r.confirmedMissing(a):
		a.Decision = "missing_log_free"
		a.Receipt = "missing"
	default:
		if r != nil && r.State == "charged" {
			a.Decision = "upstream_charged"
			a.Receipt = "charged"
		}
		return
	}
	a.Waived = true
	c.BalanceCost, c.APIKeyQuotaCost, c.APIKeyRateLimitCost, c.PlatformQuotaCost = 0, 0, 0, 0
	c.SubscriptionCost = 0
	if c.AgentPricing != nil {
		terms := *c.AgentPricing
		terms.BaseCost, terms.CustomerCost, terms.PurchaseAmount, terms.CommissionAmount = 0, 0, 0, 0
		c.AgentPricing, u.AgentPricing = &terms, &terms
	}
	c.QuotedActualCost = new(float64)
	u.ActualCost, u.CustomerCostDetails, u.SLAExcluded = 0, nil, true
}

// The usage journal owns the hard deadline. Even a crash during a lookup leaves
// an ordinary pending charge for the existing recovery consumer.
func (p *UsageRecordWorkerPool) StartReceiptReviews(s *OpenAIGatewayService) {
	if p == nil || p.billingRecoveryCtx == nil || s == nil || s.accountRepo == nil || s.httpUpstream == nil {
		return
	}
	store := receiptReviewStore(s.usageBillingRepo)
	if store == nil {
		return
	}
	ctx := p.billingRecoveryCtx
	p.lifecycleWg.Add(1)
	go func() {
		defer p.lifecycleWg.Done()
		ticker := time.NewTicker(receiptReviewPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cycle, done := context.WithTimeout(ctx, 60*time.Second)
				err := s.reviewReceiptBatch(cycle, store)
				done()
				if err != nil && ctx.Err() == nil {
					slog.Warn("billing.receipt_review_failed", "error", err)
				}
			}
		}
	}()
}

func (s *OpenAIGatewayService) reviewReceiptBatch(ctx context.Context, store newAPIReviewStore) error {
	jobs, err := store.ClaimNewAPIReviews(ctx)
	if err != nil || len(jobs) == 0 {
		return err
	}
	// Resolve credentials afresh. Group by the full request-time billing
	// identity (origin, tenant, key and proxy), never by supplier name.
	byID := make(map[int64][]int)
	var ids []int64
	for i := range jobs {
		id := jobs[i].Event.Command.AccountID
		if len(byID[id]) == 0 {
			ids = append(ids, id)
		}
		byID[id] = append(byID[id], i)
		jobs[i].Review.State = "identity_changed"
	}
	accounts, err := s.accountRepo.GetByIDs(ctx, ids)
	if err != nil {
		return store.SaveNewAPIReviews(ctx, jobs)
	}
	type batch struct {
		account *Account
		indices []int
	}
	batches := make(map[string]*batch)
	for _, account := range accounts {
		if !receiptAccount(account) {
			continue
		}
		hash := NewAPIAccountFingerprint(account)
		for _, i := range byID[account.ID] {
			if jobs[i].Event.Command.ReviewAccountFingerprint != hash {
				continue
			}
			if batches[hash] == nil {
				batches[hash] = &batch{account: account}
			}
			batches[hash].indices = append(batches[hash].indices, i)
		}
	}
	var wg sync.WaitGroup
	for hash, b := range batches {
		select {
		case newAPIReceiptSlots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return ctx.Err()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-newAPIReceiptSlots }()
			v := perRequestVerifier{s.settingService, s.cfg, s.httpUpstream, s.validateUpstreamBaseURL}
			fetch, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			site := canonicalFinalReceiptSite(b.account.GetCredential("base_url"))
			body, status := v.fetchNewAPIReceipts(fetch, b.account, site)
			var page *receiptPage
			if fetch.Err() == nil {
				page = parseReceiptPage(body, time.Now().Unix())
			}
			for _, i := range b.indices {
				jobs[i].Review.HTTPStatus = status
				jobs[i].check(page, hash)
				if status == http.StatusTooManyRequests {
					jobs[i].Review.State = "rate_limited"
				} else if status == http.StatusOK && page == nil {
					jobs[i].Review.State = "invalid_page"
				}
			}
		}()
	}
	wg.Wait()
	return store.SaveNewAPIReviews(ctx, jobs)
}
