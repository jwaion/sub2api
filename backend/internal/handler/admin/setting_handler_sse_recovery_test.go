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
			"openai_sse_recovery_enabled":               want.Enabled,
			"openai_sse_recovery_precise_enabled":       want.PreciseEnabled,
			"openai_sse_recovery_lossy_enabled":         want.LossyEnabled,
			"openai_sse_recovery_next_turn_enabled":     want.NextTurnEnabled,
			"openai_sse_recovery_cross_thread_enabled":  want.CrossThreadEnabled,
			"openai_sse_recovery_ttl_hours":             float64(want.TTLHours),
			"openai_400_omit_encrypted_history_enabled": true,
			"openai_409_omit_encrypted_history_enabled": false,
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
	want := service.OpenAISSERecoverySettings{Enabled: true, PreciseEnabled: true, NextTurnEnabled: true, CrossThreadEnabled: true, TTLHours: 24}
	check(get(), want)
	want = service.OpenAISSERecoverySettings{Enabled: true, LossyEnabled: true, TTLHours: 168}
	check(doUpdateSettings(t, h, map[string]any{
		"openai_sse_recovery_precise_enabled": false, "openai_sse_recovery_lossy_enabled": true,
		"openai_sse_recovery_next_turn_enabled": false, "openai_sse_recovery_cross_thread_enabled": false,
		"openai_sse_recovery_ttl_hours": 168,
	}, nil), want)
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
	check(get(), want)
}

func TestUpdateSettingsOpenAISSERecoveryRejectsInvalidPayload(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeyOpenAISSERecoveryEnabled: "true"})
	for _, invalid := range []any{nil, 0, -1, 169, 1.5, "24", true} {
		w := doUpdateSettings(t, h, map[string]any{"openai_sse_recovery_enabled": false, "openai_sse_recovery_ttl_hours": invalid}, nil)
		require.Equal(t, http.StatusBadRequest, w.Code, "bad TTL %v", invalid)
	}
	for _, invalid := range []any{nil, "true", 1} {
		w := doUpdateSettings(t, h, map[string]any{"openai_sse_recovery_lossy_enabled": invalid}, nil)
		require.Equal(t, http.StatusBadRequest, w.Code, "bad switch %v", invalid)
	}
	require.Nil(t, repo.lastUpdates)
	require.Equal(t, "true", repo.values[service.SettingKeyOpenAISSERecoveryEnabled])
}
