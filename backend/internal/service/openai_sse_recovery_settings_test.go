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
	want := OpenAISSERecoverySettings{Enabled: true, PreciseEnabled: true, NextTurnEnabled: true, CrossThreadEnabled: true, TTLHours: 24}
	require.Equal(t, want, (*SettingService)(nil).GetOpenAISSERecoverySettings(t.Context()))
	repo := &forwardedIPMigrationRepoStub{values: map[string]string{}}
	s := NewSettingService(repo, &config.Config{})
	require.Equal(t, want, s.GetOpenAISSERecoverySettings(t.Context()))
	repo.values[SettingKeyOpenAISSERecoveryLossyEnabled] = "true"
	require.Equal(t, want, s.GetOpenAISSERecoverySettings(t.Context()), "ordinary reads reuse the cached snapshot")
	s.openAISSERecoveryCache.Store(&cachedOpenAISSERecoverySettings{})
	require.True(t, s.GetOpenAISSERecoverySettings(t.Context()).LossyEnabled)
	s.openAISSERecoveryCache.Store(&cachedOpenAISSERecoverySettings{})
	repo.getMultipleErr = errors.New("read failed")
	require.Equal(t, OpenAISSERecoverySettings{TTLHours: 24}, s.GetOpenAISSERecoverySettings(t.Context()))
	require.Equal(t, want, parseOpenAISSERecoverySettings(map[string]string{
		SettingKeyOpenAISSERecoveryLossyEnabled: "bad",
		SettingKeyOpenAISSERecoveryTTLHours:     "3456",
	}))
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
	want := OpenAISSERecoverySettings{TTLHours: 13}
	err := s.UpdateSettings(t.Context(), &SystemSettings{OpenAISSERecovery: want})
	close(repo.resume)
	require.NoError(t, err)
	require.Equal(t, want, <-ch)
	require.Equal(t, want, s.GetOpenAISSERecoverySettings(t.Context()))
}
