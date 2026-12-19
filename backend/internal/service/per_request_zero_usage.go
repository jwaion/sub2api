package service

import (
	"context"
	"crypto/sha256"
	"slices"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

// PerRequestZeroUsageAudit records the decision without exposing supplier
// credentials, response data or a customer's prompts.
type PerRequestZeroUsageAudit struct {
	Mode      string `json:"mode"`
	Decision  string `json:"decision"`
	Failure   string `json:"failure,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Source    string `json:"source,omitempty"`
	Receipt   string `json:"receipt,omitempty"`
	StartedAt int64  `json:"started_at,omitempty"`
	EndedAt   int64  `json:"ended_at,omitempty"`
	Waived    bool   `json:"waived"`
}

func (a *PerRequestZeroUsageAudit) verified() bool {
	return a != nil && a.Decision == "verified_no_charge"
}
func (a *PerRequestZeroUsageAudit) waived() bool { return a != nil && a.Waived }

type perRequestVerifier struct {
	settings     *SettingService
	cfg          *config.Config
	httpUpstream HTTPUpstream
	validate     func(string) (string, error)
}

type perRequestZeroInput struct {
	account                                  *Account
	model                                    string
	failure                                  string
	first, output, disconnected, retried, ws bool
}

// Both billing paths call this after final model/tier pricing. Other priced
// units such as media, search or an explicit cache charge are screened first.
// A policy waiver does not change supplier costs without a final zero receipt.
func (s perRequestVerifier) apply(ctx context.Context, cost *CostBreakdown, in perRequestZeroInput) *PerRequestZeroUsageAudit {
	if cost == nil || cost.BillingMode != string(BillingModePerRequest) || cost.ActualCost <= 0 || in.account == nil {
		return nil
	}
	e := perRequestEvidenceFrom(ctx)
	if e.tool {
		return nil
	}
	var policy PerRequestZeroUsagePolicy
	if e.policy != nil {
		policy = *e.policy
	} else {
		policy = s.settings.GetPerRequestZeroUsagePolicy(ctx)
		if s.settings == nil && s.cfg != nil {
			policy.FinalReceiptSites = s.cfg.Billing.NewAPIFinalReceiptSites
		}
	}
	audit := &PerRequestZeroUsageAudit{Mode: policy.Mode, RequestID: e.requestID, Failure: in.failure}
	if !e.started.IsZero() {
		audit.StartedAt = e.started.Unix()
	}
	if !e.ended.IsZero() {
		audit.EndedAt = e.ended.Unix()
	}
	if e.failed && !e.complete {
		audit.Failure = "upstream_error"
	}
	// A role-only frame can start legacy TTFT. Trust a completely parsed body
	// over that timing metric, and retain the latter as a fallback for other paths.
	actual := in.output || e.output || (in.first && !e.eof && !e.failed)
	retried := in.retried || e.attempts > 1
	failure := audit.Failure != "" && !actual && !e.uncertain && !e.complete && !in.disconnected && !retried && !in.ws
	switch {
	case e.uncertain:
		audit.Decision = "ambiguous_response"
	case policy.Mode == PerRequestZeroUsageModeAlwaysFree:
		audit.Decision = "policy_free"
		audit.Waived = true
	case actual:
		audit.Decision = "output_observed"
	case policy.Mode == PerRequestZeroUsageModeZeroText && (e.attempts == 0 || (!e.eof && !e.failed && !e.complete && in.failure == "")):
		audit.Decision = "unverified"
	case !failure && policy.Mode != PerRequestZeroUsageModeZeroText:
		audit.Decision = "no_confirmed_failure"
		if retried {
			audit.Decision = "multiple_attempts"
		}
	default:
		trusted := s.verify(ctx, policy, in, e, audit)
		switch {
		case audit.Receipt == "charged":
			audit.Decision = "upstream_charged"
		case trusted && failure && audit.Receipt == "reported_zero":
			audit.Decision = "verified_no_charge"
			audit.Waived = true
		case policy.Mode == PerRequestZeroUsageModeZeroText:
			audit.Decision = "empty_text_free"
			audit.Waived = true
		case audit.Receipt == "reported_zero":
			audit.Decision = "reported_zero_pending"
		default:
			audit.Decision = "unverified"
		}
	}
	if audit.waived() {
		cost.ActualCost = 0
	}
	if audit.verified() {
		cost.TotalCost = 0
	}
	return audit
}

// The adapter must match the actual dispatch and the configured tenant. A
// client-supplied request ID, a model name or an error code is never proof.
func (s perRequestVerifier) verify(ctx context.Context, policy PerRequestZeroUsagePolicy, in perRequestZeroInput, e perRequestEvidence, audit *PerRequestZeroUsageAudit) bool {
	a := in.account
	if e.accountID != a.ID || e.attempts == 0 || e.endpoint == "" || in.ws {
		return false
	}
	site := canonicalFinalReceiptSite(a.GetCredential("base_url"))
	if site == "" || !strings.HasPrefix(e.endpoint, site+"/") {
		return false
	}
	for _, rule := range policy.FinalDebitHeaders {
		if rule.Site != site {
			continue
		}
		audit.Source = "final_debit_header"
		audit.RequestID, audit.Receipt = finalDebitHeaderStatus(rule, e.headers, e.trailers, e.stream, e.eof)
		return true
	}
	if e.requestID == "" || a.IsShadow() || a.AuthConnectionID != "" || a.OpenAIRequestProxyEnabled() ||
		(a.Type != AccountTypeAPIKey && !a.IsGateway()) {
		return false
	}
	key := a.GetCredential("api_key")
	if key == "" || sha256.Sum256([]byte(key)) != e.credential {
		return false
	}
	audit.Source = "new_api"
	audit.Receipt = s.lookup(ctx, a, site, in.model, strings.TrimPrefix(e.endpoint, site), e)
	return slices.Contains(policy.FinalReceiptSites, site)
}
