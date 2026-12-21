package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPerRequestZeroUsagePolicyAdminRoundTrip(t *testing.T) {
	const key = service.SettingKeyPerRequestZeroUsagePolicy
	cfg := &config.Config{Default: config.DefaultConfig{UserConcurrency: 5}}
	cfg.Billing.NewAPIFinalReceiptSites = []string{"https://old.example"}
	repo := &settingHandlerRepoStub{values: map[string]string{}}
	svc := service.NewSettingService(repo, cfg)
	h := NewSettingHandler(svc, nil, nil, nil, nil, nil, nil)
	check := func(rec *httptest.ResponseRecorder, mode string, sites []string) {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var envelope struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
		expected, err := json.Marshal(map[string]any{"mode": mode, "final_receipt_sites": sites, "final_debit_headers": []service.FinalDebitHeaderRule{}})
		require.NoError(t, err)
		require.JSONEq(t, string(expected), string(envelope.Data[key]))
	}
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		return rec
	}
	check(get(), service.DefaultPerRequestZeroUsageMode, []string{"https://old.example"})
	check(doUpdateSettings(t, h, map[string]any{"registration_enabled": true}, nil), service.DefaultPerRequestZeroUsageMode, []string{"https://old.example"})
	require.NotContains(t, repo.values, key)

	body := map[string]any{key: map[string]any{"mode": "zero_text", "final_receipt_sites": []string{"https://A.example:443/team/v1/", "https://a.example/team"}}}
	check(doUpdateSettings(t, h, body, nil), "zero_text", []string{"https://a.example/team"})
	require.JSONEq(t, `{"mode":"zero_text","final_receipt_sites":["https://a.example/team"],"final_debit_headers":[]}`, repo.values[key])
	require.Equal(t, "zero_text", svc.GetPerRequestZeroUsagePolicy(t.Context()).Mode)
	check(doUpdateSettings(t, h, map[string]any{"registration_enabled": false}, nil), "zero_text", []string{"https://a.example/team"})
	require.NotContains(t, repo.lastUpdates, key)

	body[key] = map[string]any{"mode": "verified_only", "final_receipt_sites": []string{}}
	check(doUpdateSettings(t, h, body, nil), "verified_only", []string{})
	check(get(), "verified_only", []string{})
	require.Equal(t, service.PerRequestZeroUsagePolicy{Mode: "verified_only", FinalReceiptSites: []string{}, FinalDebitHeaders: []service.FinalDebitHeaderRule{}, Configured: true}, svc.GetPerRequestZeroUsagePolicy(t.Context()))
}

func TestPerRequestZeroUsagePolicyAdminRejectsInvalidUpdates(t *testing.T) {
	const key = service.SettingKeyPerRequestZeroUsagePolicy
	const stored = `{"mode":"verified_only","final_receipt_sites":[]}`
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{key: stored})
	invalid := []any{nil, map[string]any{}, map[string]any{"mode": "always_free"}, map[string]any{"mode": "bad", "final_receipt_sites": []string{}}, map[string]any{"mode": "zero_text", "final_receipt_sites": nil}}
	for _, site := range []string{"", "http://a.example", "https://*.example", "https://user:pass@a.example", "https://a.example/?x=1", "https://a.example/#foo", "https://a.example/../team", "https://a.example/%2e%2e/team"} {
		invalid = append(invalid, map[string]any{"mode": "always_free", "final_receipt_sites": []string{site}})
	}
	for _, value := range invalid {
		rec := doUpdateSettings(t, h, map[string]any{key: value}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, "payload %v", value)
		require.Equal(t, stored, repo.values[key])
		require.Nil(t, repo.lastUpdates)
	}
}

func TestPerRequestZeroUsagePolicyAdminHeaderRules(t *testing.T) {
	const key = service.SettingKeyPerRequestZeroUsagePolicy
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	rule := service.FinalDebitHeaderRule{Site: "https://UPSTREAM.example:443/v1/", RequestIDHeader: "x-request-id", DebitHeader: "x-cost"}
	policy := map[string]any{"mode": "verified_only", "final_receipt_sites": []string{}, "final_debit_headers": []service.FinalDebitHeaderRule{rule}}
	put := func() *httptest.ResponseRecorder {
		return doUpdateSettings(t, h, map[string]any{key: policy}, nil)
	}
	rec := put()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"debit_header":"X-Cost"`)
	original := repo.values[key]
	require.JSONEq(t, `{"mode":"verified_only","final_receipt_sites":[],"final_debit_headers":[{"site":"https://upstream.example","request_id_header":"X-Request-Id","debit_header":"X-Cost"}]}`, original)
	delete(policy, "final_debit_headers")
	require.Equal(t, http.StatusOK, put().Code)
	require.Equal(t, original, repo.values[key])
	policy["final_receipt_sites"] = []string{"https://upstream.example"}
	require.Equal(t, http.StatusBadRequest, put().Code)
	policy["final_receipt_sites"] = []string{}
	sameSite := rule
	sameSite.Site = "https://upstream.example"
	sameHeader := rule
	sameHeader.DebitHeader = "X-Request-Id"
	sensitive := rule
	sensitive.RequestIDHeader = "X-Api-Key"
	for _, bad := range []any{nil, []service.FinalDebitHeaderRule{rule, sameSite}, []service.FinalDebitHeaderRule{sameHeader}, []service.FinalDebitHeaderRule{sensitive}} {
		policy["final_debit_headers"] = bad
		require.Equal(t, http.StatusBadRequest, put().Code)
		require.Equal(t, original, repo.values[key])
	}
	policy["final_debit_headers"] = []service.FinalDebitHeaderRule{}
	require.Equal(t, http.StatusOK, put().Code)
	require.JSONEq(t, `{"mode":"verified_only","final_receipt_sites":[],"final_debit_headers":[]}`, repo.values[key])
}

func TestSettingsModelPlazaAndZeroUsageIndependentUpdates(t *testing.T) {
	const key = service.SettingKeyPerRequestZeroUsagePolicy
	const original = `{"mode":"verified_only","final_receipt_sites":[],"final_debit_headers":[{"site":"https://upstream.example","request_id_header":"X-Request-Id","debit_header":"X-Cost"}]}`
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{key: original})
	rec := doUpdateSettings(t, h, map[string]any{"model_plaza_mode": "v2", "model_plaza_performance_enabled": true}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, repo.lastUpdates, key)
	require.JSONEq(t, original, repo.values[key])

	// Older clients omit both the header rules and the new plaza fields.
	rec = doUpdateSettings(t, h, map[string]any{key: map[string]any{"mode": "zero_text", "final_receipt_sites": []string{}}}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "v2", repo.values[service.SettingKeyModelPlazaMode])
	require.Equal(t, "true", repo.values[service.SettingKeyModelPlazaPerformanceEnabled])
	require.JSONEq(t, `{"mode":"zero_text","final_receipt_sites":[],"final_debit_headers":[{"site":"https://upstream.example","request_id_header":"X-Request-Id","debit_header":"X-Cost"}]}`, repo.values[key])
}

func TestPerRequestZeroUsageReviewAdminRoundTrip(t *testing.T) {
	const key = service.SettingKeyPerRequestZeroUsagePolicy
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	policy := map[string]any{"mode": "review_failed", "final_receipt_sites": []string{}}
	put := func() *httptest.ResponseRecorder { return doUpdateSettings(t, h, map[string]any{key: policy}, nil) }
	resp := put()
	require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
	require.JSONEq(t, `{"mode":"review_failed","final_receipt_sites":[],"final_debit_headers":[]}`, repo.values[key])
	policy["mode"] = "verified_only"
	require.Equal(t, http.StatusOK, put().Code)
	require.JSONEq(t, `{"mode":"verified_only","final_receipt_sites":[],"final_debit_headers":[]}`, repo.values[key])
}
