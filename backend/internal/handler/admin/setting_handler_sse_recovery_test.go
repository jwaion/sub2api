//go:build unit

package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUpdateSettingsOpenAISSERecoveryRoundTrip(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyOpenAI400OmitEncryptedHistoryEnabled: "true",
		service.SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "false",
	})
	check := func(rec *httptest.ResponseRecorder, want service.OpenAISSERecoverySettings) {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var envelope struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
		require.Subset(t, envelope.Data, map[string]any{
			"openai_sse_recovery_enabled":                    want.Enabled,
			"openai_sse_recovery_precise_enabled":            want.PreciseEnabled,
			"openai_sse_recovery_lossy_enabled":              want.LossyEnabled,
			"openai_sse_recovery_next_turn_enabled":          want.NextTurnEnabled,
			"openai_sse_recovery_cross_thread_enabled":       want.CrossThreadEnabled,
			"openai_sse_recovery_ttl_hours":                  float64(want.TTLHours),
			"openai_sse_recovery_redacted_enabled":           want.RedactedEnabled,
			"openai_sse_recovery_suspect_enabled":            want.SuspectEnabled,
			"openai_sse_recovery_suspect_ttl_minutes":        float64(want.SuspectTTLMinutes),
			"openai_sse_recovery_enhanced_output_enabled":    want.EnhancedOutputEnabled,
			"openai_admission_recovery_enabled":              want.AdmissionEnabled,
			"openai_admission_recovery_same_account_enabled": want.AdmissionSameAccountEnabled,
			"openai_admission_recovery_failover_enabled":     want.AdmissionFailoverEnabled,
			"openai_admission_recovery_delay_ms":             float64(want.AdmissionDelayMS),
			"openai_400_omit_encrypted_history_enabled":      true,
			"openai_409_omit_encrypted_history_enabled":      false,
		})
		require.Equal(t, want, h.settingService.GetOpenAISSERecoverySettings(t.Context()))
	}
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		return rec
	}
	want := service.OpenAISSERecoverySettings{
		Enabled: true, PreciseEnabled: true, NextTurnEnabled: true, CrossThreadEnabled: true, TTLHours: 24,
		RedactedEnabled: true, SuspectTTLMinutes: 10, EnhancedOutputEnabled: true,
		AdmissionSameAccountEnabled: true, AdmissionFailoverEnabled: true, AdmissionDelayMS: 500,
	}
	check(get(), want)
	previous := want
	want.RedactedEnabled = false
	want.SuspectEnabled = true
	want.SuspectTTLMinutes = 30
	want.EnhancedOutputEnabled = false
	want.AdmissionEnabled = true
	want.AdmissionSameAccountEnabled = false
	want.AdmissionFailoverEnabled = false
	want.AdmissionDelayMS = 0
	newFields := map[string]any{
		"openai_sse_recovery_redacted_enabled":           false,
		"openai_sse_recovery_suspect_enabled":            true,
		"openai_sse_recovery_suspect_ttl_minutes":        30,
		"openai_sse_recovery_enhanced_output_enabled":    false,
		"openai_admission_recovery_enabled":              true,
		"openai_admission_recovery_same_account_enabled": false,
		"openai_admission_recovery_failover_enabled":     false,
		"openai_admission_recovery_delay_ms":             0,
	}
	check(doUpdateSettings(t, h, newFields, nil), want)
	changed := diffSettings(&service.SystemSettings{OpenAISSERecovery: previous}, &service.SystemSettings{OpenAISSERecovery: want}, nil, nil, UpdateSettingsRequest{})
	require.Len(t, changed, len(newFields))
	for key := range newFields {
		require.Contains(t, changed, key)
	}
	// Old frontends know only the original SSE fields.
	want.PreciseEnabled = false
	want.LossyEnabled = true
	want.NextTurnEnabled = false
	want.CrossThreadEnabled = false
	want.TTLHours = 168
	check(doUpdateSettings(t, h, map[string]any{
		"openai_sse_recovery_precise_enabled": false, "openai_sse_recovery_lossy_enabled": true,
		"openai_sse_recovery_next_turn_enabled": false, "openai_sse_recovery_cross_thread_enabled": false,
		"openai_sse_recovery_ttl_hours": 168,
	}, nil), want)
	for key := range newFields {
		require.NotContains(t, repo.lastUpdates, key)
	}
	// Toggling the master leaves the other choices stored. A partial update
	// must not write unrelated flags, even if a different admin changes them.
	for _, enabled := range []bool{false, true} {
		want.Enabled = enabled
		check(doUpdateSettings(t, h, map[string]any{"openai_sse_recovery_enabled": enabled}, nil), want)
		require.NotContains(t, repo.lastUpdates, service.SettingKeyOpenAISSERecoveryLossyEnabled)
	}
	check(doUpdateSettings(t, h, map[string]any{"site_name": "Unrelated"}, nil), want)
	for _, key := range service.OpenAISSERecoverySettingKeys() {
		require.NotContains(t, repo.lastUpdates, key)
	}
	want.TTLHours = 1
	want.LossyEnabled = false
	check(doUpdateSettings(t, h, map[string]any{"openai_sse_recovery_ttl_hours": 1, "openai_sse_recovery_lossy_enabled": false}, nil), want)
	want.SuspectTTLMinutes, want.AdmissionDelayMS = 1, 3000
	check(doUpdateSettings(t, h, map[string]any{
		"openai_sse_recovery_suspect_ttl_minutes": 1,
		"openai_admission_recovery_delay_ms":      3000,
	}, nil), want)
	want.AdmissionEnabled = false
	check(doUpdateSettings(t, h, map[string]any{"openai_admission_recovery_enabled": false}, nil), want)
	require.NotContains(t, repo.lastUpdates, service.SettingKeyOpenAIAdmissionRecoveryDelayMS)
	check(get(), want)
}

func TestUpdateSettingsOpenAISSERecoveryRejectsInvalidPayload(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeyOpenAISSERecoveryEnabled: "true"})
	for _, key := range service.OpenAISSERecoverySettingKeys() {
		invalid := []any{nil, "true", 1}
		switch key {
		case service.SettingKeyOpenAISSERecoveryTTLHours:
			invalid = []any{nil, 0, -1, 169, 1.5, "24", true}
		case service.SettingKeyOpenAISSERecoverySuspectTTLMinutes:
			invalid = []any{nil, 0, -1, 31, 1.5, "10", true}
		case service.SettingKeyOpenAIAdmissionRecoveryDelayMS:
			invalid = []any{nil, -1, 3001, 1.5, "0", true}
		}
		for _, v := range invalid {
			body := map[string]any{"openai_sse_recovery_enabled": false}
			body[key] = v
			w := doUpdateSettings(t, h, body, nil)
			require.Equal(t, http.StatusBadRequest, w.Code, "bad %s %v", key, v)
		}
	}
	require.Nil(t, repo.lastUpdates)
	require.Equal(t, "true", repo.values[service.SettingKeyOpenAISSERecoveryEnabled])
}
