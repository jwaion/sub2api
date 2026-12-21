package service

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"golang.org/x/net/http/httpguts"
)

const (
	PerRequestZeroUsageModeReviewFailed = "review_failed"
	PerRequestZeroUsageModeVerifiedOnly = "verified_only"
	PerRequestZeroUsageModeZeroText     = "zero_text"
	PerRequestZeroUsageModeAlwaysFree   = "always_free"
	DefaultPerRequestZeroUsageMode      = PerRequestZeroUsageModeReviewFailed
)

// Each exact HTTPS site has a single trusted source of final debit evidence.
type FinalDebitHeaderRule struct {
	Site            string `json:"site"`
	RequestIDHeader string `json:"request_id_header"`
	DebitHeader     string `json:"debit_header"`
}

// Persist the mode and its evidence sources in one row. An explicit [] overrides the deployment list.
type PerRequestZeroUsagePolicy struct {
	Mode              string                 `json:"mode"`
	FinalReceiptSites []string               `json:"final_receipt_sites"`
	FinalDebitHeaders []FinalDebitHeaderRule `json:"final_debit_headers"`
	// Configured prevents falling back to file settings after a DB read error.
	Configured bool `json:"-"`
}

// Old clients omit final_debit_headers. Distinguish this from an explicit
// empty list, and reject null so it cannot silently disable a source.
func (p *PerRequestZeroUsagePolicy) UnmarshalJSON(data []byte) error {
	var fields struct {
		Mode              string          `json:"mode"`
		FinalReceiptSites []string        `json:"final_receipt_sites"`
		FinalDebitHeaders json.RawMessage `json:"final_debit_headers"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	var rules []FinalDebitHeaderRule
	if fields.FinalDebitHeaders != nil {
		if err := json.Unmarshal(fields.FinalDebitHeaders, &rules); err != nil || rules == nil {
			return errors.New("final_debit_headers must be an array")
		}
	}
	*p = PerRequestZeroUsagePolicy{Mode: fields.Mode, FinalReceiptSites: fields.FinalReceiptSites, FinalDebitHeaders: rules}
	return nil
}

func canonicalFinalReceiptSite(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || strings.HasSuffix(u.Host, ":") ||
		strings.ContainsAny(raw, "*?#\\") || strings.ContainsAny(u.Path, "*\\") {
		return ""
	}
	segments := strings.Split(u.Path, "/")
	if slices.Contains(segments, ".") || slices.Contains(segments, "..") {
		return ""
	}
	site, err := CanonicalNewAPISite(raw)
	if err != nil || strings.HasSuffix(site, "/v1") {
		return ""
	}
	return site
}

func canonicalFinalDebitHeader(raw string) string {
	name := strings.TrimSpace(raw)
	lower := strings.ToLower(name)
	if len(name) <= 2 || len(name) > maxUpstreamRequestIDHeaderNameLen ||
		!strings.HasPrefix(lower, "x-") || !httpguts.ValidHeaderFieldName(name) || strings.Contains(name, "*") ||
		isHeaderOverrideBlockedName(lower) || isSensitiveKey(lower) {
		return ""
	}
	// Also reject alternate spellings of authentication and forwarding headers.
	compact := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, lower)
	if len(compact) <= 1 {
		return ""
	}
	for _, forbidden := range []string{"auth", "key", "proxy", "forwarded", "realip", "clientip", "clientrequestid"} {
		if strings.Contains(compact, forbidden) {
			return ""
		}
	}
	return http.CanonicalHeaderKey(name)
}

func (p *PerRequestZeroUsagePolicy) normalize() error {
	const reason = "INVALID_PER_REQUEST_ZERO_USAGE_POLICY"
	switch p.Mode {
	case PerRequestZeroUsageModeReviewFailed, PerRequestZeroUsageModeVerifiedOnly, PerRequestZeroUsageModeZeroText, PerRequestZeroUsageModeAlwaysFree:
	default:
		return infraerrors.BadRequest(reason, "mode must be review_failed, verified_only, zero_text or always_free")
	}
	if p.FinalReceiptSites == nil {
		return infraerrors.BadRequest(reason, "final_receipt_sites must be an explicit array")
	}
	sites := make([]string, 0, len(p.FinalReceiptSites))
	seen := make(map[string]bool, len(p.FinalReceiptSites)+len(p.FinalDebitHeaders))
	for _, raw := range p.FinalReceiptSites {
		site := canonicalFinalReceiptSite(raw)
		if site == "" {
			return infraerrors.BadRequest(reason, "final_receipt_sites must contain exact HTTPS site URLs")
		}
		if !seen[site] {
			sites = append(sites, site)
			seen[site] = true
		}
	}
	rules := make([]FinalDebitHeaderRule, 0, len(p.FinalDebitHeaders))
	for _, rule := range p.FinalDebitHeaders {
		rule.Site = canonicalFinalReceiptSite(rule.Site)
		if rule.Site == "" || seen[rule.Site] {
			return infraerrors.BadRequest(reason, "final_debit_headers must use distinct HTTPS sites outside final_receipt_sites")
		}
		rule.RequestIDHeader = canonicalFinalDebitHeader(rule.RequestIDHeader)
		rule.DebitHeader = canonicalFinalDebitHeader(rule.DebitHeader)
		if rule.RequestIDHeader == "" || rule.DebitHeader == "" || rule.RequestIDHeader == rule.DebitHeader {
			return infraerrors.BadRequest(reason, "final_debit_headers requires two distinct, non-sensitive X- header names")
		}
		rules = append(rules, rule)
		seen[rule.Site] = true
	}
	p.FinalReceiptSites = sites
	p.FinalDebitHeaders = rules
	return nil
}

func closedPerRequestZeroUsagePolicy() PerRequestZeroUsagePolicy {
	return PerRequestZeroUsagePolicy{Mode: PerRequestZeroUsageModeVerifiedOnly, FinalReceiptSites: []string{}, FinalDebitHeaders: []FinalDebitHeaderRule{}, Configured: true}
}

// Only a missing row permits inheriting the deployment defaults. A damaged row
// must not enable free requests or revive previously removed trusted sites.
func (s *SettingService) perRequestZeroUsageFromValue(raw string, configured bool) PerRequestZeroUsagePolicy {
	var policy PerRequestZeroUsagePolicy
	if configured {
		if json.Unmarshal([]byte(raw), &policy) != nil {
			return closedPerRequestZeroUsagePolicy()
		}
		policy.Configured = true
	} else {
		policy.Mode = DefaultPerRequestZeroUsageMode
		policy.FinalReceiptSites = []string{}
		if s != nil && s.cfg != nil {
			policy.FinalReceiptSites = append(policy.FinalReceiptSites, s.cfg.Billing.NewAPIFinalReceiptSites...)
		}
	}
	if policy.normalize() != nil {
		return closedPerRequestZeroUsagePolicy()
	}
	return policy
}

type cachedPerRequestZeroUsagePolicy struct {
	policy  PerRequestZeroUsagePolicy
	expires time.Time
}

func (s *SettingService) GetPerRequestZeroUsagePolicy(ctx context.Context) PerRequestZeroUsagePolicy {
	if s == nil || s.settingRepo == nil {
		return s.perRequestZeroUsageFromValue("", false)
	}
	for {
		if entry := s.perRequestZeroUsageCache.Load(); entry != nil && time.Now().Before(entry.expires) {
			policy := entry.policy
			policy.FinalReceiptSites = slices.Clone(policy.FinalReceiptSites)
			policy.FinalDebitHeaders = slices.Clone(policy.FinalDebitHeaders)
			return policy
		}
		_, _, _ = s.perRequestZeroUsageRefresh.Do(SettingKeyPerRequestZeroUsagePolicy, func() (any, error) {
			old := s.perRequestZeroUsageCache.Load()
			if old != nil && time.Now().Before(old.expires) {
				return nil, nil
			}
			dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			raw, err := s.settingRepo.GetValue(dbCtx, SettingKeyPerRequestZeroUsagePolicy)
			ttl := 30 * time.Second
			var policy PerRequestZeroUsagePolicy
			if err == nil || errors.Is(err, ErrSettingNotFound) {
				policy = s.perRequestZeroUsageFromValue(raw, err == nil)
			} else {
				slog.Warn("billing.per_request_zero_usage_policy_unavailable", "error", err)
				policy = closedPerRequestZeroUsagePolicy()
				ttl = 5 * time.Second
			}
			// A concurrent admin save replaces the old pointer. In that case
			// all readers repeat the lookup against the committed policy.
			s.perRequestZeroUsageCache.CompareAndSwap(old, &cachedPerRequestZeroUsagePolicy{policy, time.Now().Add(ttl)})
			return nil, nil
		})
	}
}
