//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAISSERecoverySettingsDefaultAndFailClosed(t *testing.T) {
	want := OpenAISSERecoverySettings{
		Enabled: true, PreciseEnabled: true, NextTurnEnabled: true, CrossThreadEnabled: true, TTLHours: 24,
		RedactedEnabled: true, SuspectTTLMinutes: 10, EnhancedOutputEnabled: true,
		AdmissionSameAccountEnabled: true, AdmissionFailoverEnabled: true, AdmissionDelayMS: 500,
	}
	require.Equal(t, want, (*SettingService)(nil).GetOpenAISSERecoverySettings(t.Context()))
	repo := &forwardedIPMigrationRepoStub{values: map[string]string{}}
	s := NewSettingService(repo, &config.Config{})
	require.Equal(t, want, s.GetOpenAISSERecoverySettings(t.Context()))
	repo.values[SettingKeyOpenAISSERecoveryLossyEnabled] = "true"
	repo.values[SettingKeyOpenAISSERecoverySuspectEnabled] = "true"
	repo.values[SettingKeyOpenAIAdmissionRecoveryEnabled] = "true"
	repo.values[SettingKeyOpenAIAdmissionRecoveryDelayMS] = "0"
	require.Equal(t, want, s.GetOpenAISSERecoverySettings(t.Context()), "ordinary reads reuse the cached snapshot")
	s.openAISSERecoveryCache.Store(&cachedOpenAISSERecoverySettings{})
	refreshed := s.GetOpenAISSERecoverySettings(t.Context())
	require.True(t, refreshed.LossyEnabled)
	require.True(t, refreshed.SuspectEnabled)
	require.True(t, refreshed.AdmissionEnabled)
	require.Zero(t, refreshed.AdmissionDelayMS)
	s.openAISSERecoveryCache.Store(&cachedOpenAISSERecoverySettings{})
	repo.getMultipleErr = errors.New("read failed")
	require.Equal(t, OpenAISSERecoverySettings{TTLHours: 24, SuspectTTLMinutes: 10, AdmissionDelayMS: 500}, s.GetOpenAISSERecoverySettings(t.Context()))
	require.Equal(t, want, parseOpenAISSERecoverySettings(map[string]string{
		SettingKeyOpenAISSERecoveryLossyEnabled:      "bad",
		SettingKeyOpenAISSERecoveryTTLHours:          "3456",
		SettingKeyOpenAISSERecoverySuspectEnabled:    "1",
		SettingKeyOpenAISSERecoverySuspectTTLMinutes: "0",
		SettingKeyOpenAIAdmissionRecoveryEnabled:     "TRUE",
		SettingKeyOpenAIAdmissionRecoveryDelayMS:     "bad",
	}))
	require.Equal(t, want, parseOpenAISSERecoverySettings(map[string]string{
		SettingKeyOpenAISSERecoverySuspectTTLMinutes: "31",
		SettingKeyOpenAIAdmissionRecoveryDelayMS:     "3001",
	}))
	malformed := parseOpenAISSERecoverySettings(map[string]string{
		SettingKeyOpenAISSERecoveryRedactedEnabled:          "bad",
		SettingKeyOpenAISSERecoveryEnhancedOutputEnabled:    "bad",
		SettingKeyOpenAIAdmissionRecoverySameAccountEnabled: "bad",
		SettingKeyOpenAIAdmissionRecoveryFailoverEnabled:    "bad",
	})
	require.False(t, malformed.RedactedEnabled)
	require.False(t, malformed.EnhancedOutputEnabled)
	require.False(t, malformed.AdmissionSameAccountEnabled)
	require.False(t, malformed.AdmissionFailoverEnabled)
}

func TestOpenAISSERecoverySettingsRejectInvalidSave(t *testing.T) {
	repo := &forwardedIPMigrationRepoStub{values: map[string]string{}}
	s := NewSettingService(repo, &config.Config{})
	for _, tc := range []struct {
		minutes, delay int
		key            string
	}{
		{0, 500, SettingKeyOpenAISSERecoverySuspectTTLMinutes},
		{31, 500, SettingKeyOpenAISSERecoverySuspectTTLMinutes},
		{10, -1, SettingKeyOpenAIAdmissionRecoveryDelayMS},
		{10, 3001, SettingKeyOpenAIAdmissionRecoveryDelayMS},
	} {
		policy := parseOpenAISSERecoverySettings(nil)
		policy.SuspectTTLMinutes, policy.AdmissionDelayMS = tc.minutes, tc.delay
		err := s.UpdateSettings(t.Context(), &SystemSettings{OpenAISSERecovery: policy})
		require.ErrorContains(t, err, tc.key)
	}
	require.Nil(t, repo.updates)
}

type sseRecoveryBlockedRepo struct {
	authSourceDefaultsRepoStub
	started, resume chan struct{}
}

func (r *sseRecoveryBlockedRepo) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	result, err := r.authSourceDefaultsRepoStub.GetMultiple(ctx, keys)
	if len(keys) > 0 && keys[0] == SettingKeyOpenAISSERecoveryEnabled && r.started != nil {
		started := r.started
		r.started = nil
		close(started)
		<-r.resume
	}
	return result, err
}

func TestOpenAISSERecoverySettingsConcurrentSaveWins(t *testing.T) {
	started := make(chan struct{})
	repo := &sseRecoveryBlockedRepo{
		authSourceDefaultsRepoStub: authSourceDefaultsRepoStub{values: map[string]string{SettingKeyOpenAISSERecoveryLossyEnabled: "true"}},
		started:                    started, resume: make(chan struct{}),
	}
	s := NewSettingService(repo, &config.Config{})
	resetGatewayForwardingSettingsCacheForTest(t)
	defer s.refreshCachedSettings(&SystemSettings{})
	ch := make(chan OpenAISSERecoverySettings, 1)
	go func() { ch <- s.GetOpenAISSERecoverySettings(t.Context()) }()
	<-started
	want := OpenAISSERecoverySettings{TTLHours: 13, SuspectTTLMinutes: 7, AdmissionEnabled: true, AdmissionDelayMS: 225}
	err := s.UpdateSettings(t.Context(), &SystemSettings{OpenAISSERecovery: want})
	close(repo.resume)
	require.NoError(t, err)
	require.Equal(t, want, <-ch)
	require.Equal(t, want, s.GetOpenAISSERecoverySettings(t.Context()))
}
