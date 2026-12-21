package service

import (
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestPerRequestZeroUsagePolicyCacheAndOverride(t *testing.T) {
	ctx := t.Context()
	cfg := &config.Config{}
	cfg.Billing.NewAPIFinalReceiptSites = []string{"https://SITE.example:443/team/v1/", "https://site.example/team"}
	repo := &panelRateLimitSettingRepo{}
	s := NewSettingService(repo, cfg)

	initial := s.GetPerRequestZeroUsagePolicy(ctx)
	require.Equal(t, PerRequestZeroUsagePolicy{Mode: DefaultPerRequestZeroUsageMode, FinalReceiptSites: []string{"https://site.example/team"}, FinalDebitHeaders: []FinalDebitHeaderRule{}}, initial)
	initial.FinalReceiptSites[0] = "https://changed.example"
	require.Equal(t, []string{"https://site.example/team"}, s.GetPerRequestZeroUsagePolicy(ctx).FinalReceiptSites)
	require.Equal(t, 1, repo.getValueCalls)
	require.Empty(t, repo.values)

	for _, mode := range []string{"always_free", "zero_text", "verified_only", "review_failed"} {
		policy := &PerRequestZeroUsagePolicy{Mode: mode, FinalReceiptSites: []string{}}
		require.NoError(t, s.UpdateSettings(ctx, &SystemSettings{PerRequestZeroUsagePolicy: policy}))
		want := PerRequestZeroUsagePolicy{Mode: mode, FinalReceiptSites: []string{}, FinalDebitHeaders: []FinalDebitHeaderRule{}, Configured: true}
		require.Equal(t, want, s.GetPerRequestZeroUsagePolicy(ctx))
		require.Equal(t, want, NewSettingService(repo, cfg).GetPerRequestZeroUsagePolicy(ctx))
		stored, err := s.GetAllSettings(ctx)
		require.NoError(t, err)
		require.Equal(t, &want, stored.PerRequestZeroUsagePolicy)
	}
	require.Equal(t, "https://SITE.example:443/team/v1/", cfg.Billing.NewAPIFinalReceiptSites[0])
}

func TestPerRequestZeroUsagePolicyFailsClosed(t *testing.T) {
	cfg := &config.Config{}
	cfg.Billing.NewAPIFinalReceiptSites = []string{"https://old.example"}
	want := PerRequestZeroUsagePolicy{Mode: "verified_only", FinalReceiptSites: []string{}, FinalDebitHeaders: []FinalDebitHeaderRule{}, Configured: true}
	for _, raw := range []string{"", "{", "null", `{"mode":"unknown","final_receipt_sites":[]}`, `{"mode":"always_free"}`, `{"mode":"zero_text","final_receipt_sites":null}`, `{"mode":"always_free","final_receipt_sites":["http://bad.example"]}`, `{"mode":"always_free","final_receipt_sites":[],"final_debit_headers":null}`} {
		repo := &panelRateLimitSettingRepo{values: map[string]string{SettingKeyPerRequestZeroUsagePolicy: raw}}
		s := NewSettingService(repo, cfg)
		require.Equal(t, want, s.GetPerRequestZeroUsagePolicy(t.Context()), "invalid row %q", raw)
	}
	repo := &panelRateLimitSettingRepo{getValueErr: errors.New("offline")}
	s := NewSettingService(repo, cfg)
	require.Equal(t, want, s.GetPerRequestZeroUsagePolicy(t.Context()))
	require.Equal(t, want, s.GetPerRequestZeroUsagePolicy(t.Context()))
	require.Equal(t, 1, repo.getValueCalls)
}

func TestPerRequestZeroUsagePolicyStaleRefreshCannotUndoAdminSave(t *testing.T) {
	ctx := t.Context()
	repo := &headerTimeoutBarrierRepo{started: make(chan struct{}), release: make(chan struct{})}
	repo.values = map[string]string{SettingKeyPerRequestZeroUsagePolicy: `{"mode":"always_free","final_receipt_sites":[]}`}
	repo.blockNext.Store(true)
	s := NewSettingService(repo, &config.Config{})
	done := make(chan PerRequestZeroUsagePolicy, 1)
	go func() { done <- s.GetPerRequestZeroUsagePolicy(ctx) }()
	select {
	case <-repo.started:
	case <-time.After(time.Second):
		t.Fatal("policy load did not start")
	}
	next := &PerRequestZeroUsagePolicy{Mode: "verified_only", FinalReceiptSites: []string{}}
	err := s.UpdateSettings(ctx, &SystemSettings{PerRequestZeroUsagePolicy: next})
	close(repo.release)
	require.NoError(t, err)
	select {
	case got := <-done:
		require.True(t, got.Configured)
		require.Equal(t, next.Mode, got.Mode)
	case <-time.After(2 * time.Second):
		t.Fatal("policy load did not finish")
	}
}

func TestPerRequestZeroUsagePolicyFinalDebitHeaders(t *testing.T) {
	repo := &panelRateLimitSettingRepo{}
	s := NewSettingService(repo, &config.Config{})
	rule := FinalDebitHeaderRule{Site: "https://UPSTREAM.example:443/v1/", RequestIDHeader: " x-REQUEST-id ", DebitHeader: "X-final-debit"}
	policy := &PerRequestZeroUsagePolicy{Mode: "verified_only", FinalReceiptSites: []string{}, FinalDebitHeaders: []FinalDebitHeaderRule{rule}}
	require.NoError(t, s.UpdateSettings(t.Context(), &SystemSettings{PerRequestZeroUsagePolicy: policy}))
	want := []FinalDebitHeaderRule{{Site: "https://upstream.example", RequestIDHeader: "X-Request-Id", DebitHeader: "X-Final-Debit"}}
	got := s.GetPerRequestZeroUsagePolicy(t.Context())
	require.Equal(t, want, got.FinalDebitHeaders)
	got.FinalDebitHeaders[0].DebitHeader = "X-Untrusted"
	require.Equal(t, want, s.GetPerRequestZeroUsagePolicy(t.Context()).FinalDebitHeaders)
	require.Equal(t, rule, policy.FinalDebitHeaders[0], "normalization must not overwrite caller-owned data")

	for _, name := range []string{"", "Authorization", "X-", "X-Invalid Name", "X-Injected\r\nHeader", "X-Api-Key", "X-Auth-Info", "X-Forwarded-For", "X-Real-IP", "X-Proxy-Status", "X-Secret", "X-Goog-Api-Key", "X-Signed-Token", "X-Session-ID", "X-Client-Request-ID", "X-Cookie", "X-*"} {
		require.Empty(t, canonicalFinalDebitHeader(name), "invalid header %q", name)
	}
}
