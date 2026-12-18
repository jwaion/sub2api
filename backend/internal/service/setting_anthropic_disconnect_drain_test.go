package service

import (
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestAnthropicDisconnectDrainLiveSettings(t *testing.T) {
	ctx := t.Context()
	cfg := &config.Config{}
	cfg.Gateway.AnthropicDisconnectDrainTimeoutSeconds = 540
	cfg.Gateway.AnthropicDisconnectDrainAccountIDs = []int64{33}
	repo := &panelRateLimitSettingRepo{}
	settings := NewSettingService(repo, cfg)
	s := &GatewayService{cfg: cfg, settingService: settings}
	const model = "claude-opus-5-5"
	account := &Account{ID: 22, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	other := &Account{ID: 33, Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	before, enabled := s.PrepareAnthropicStreamDrain(ctx)
	require.False(t, enabled)
	require.Nil(t, anthropicSlots(before))
	require.Empty(t, repo.values)
	for range 10 {
		require.Zero(t, s.AnthropicStreamDrainTimeout(ctx, account, model))
	}
	require.Equal(t, 1, repo.getValueCalls, "warm traffic must not query settings per request")
	saved := &AnthropicDisconnectDrainSettings{Enabled: true, TimeoutSeconds: 600, AccountIDs: []int64{22, 11, 22}}
	require.NoError(t, settings.SetAnthropicDisconnectDrainSettings(ctx, saved))
	require.Equal(t, []int64{22, 11, 22}, saved.AccountIDs)
	saved.AccountIDs[0] = 33
	current, enabled := s.PrepareAnthropicStreamDrain(ctx)
	require.True(t, enabled)
	require.NotNil(t, anthropicSlots(current))
	require.Equal(t, 600*time.Second, s.AnthropicStreamDrainTimeout(current, account, model))
	require.Zero(t, s.AnthropicStreamDrainTimeout(current, other, model))
	require.Zero(t, s.AnthropicStreamDrainTimeout(before, account, model), "do not detach previously unprotected requests")
	require.Equal(t, 1, repo.getValueCalls)
	secondNode := NewSettingService(repo, cfg)
	got, err := secondNode.GetAnthropicDisconnectDrainSettings(ctx)
	require.NoError(t, err)
	require.Equal(t, &AnthropicDisconnectDrainSettings{Enabled: true, TimeoutSeconds: 600, AccountIDs: []int64{11, 22}, Overridden: true}, got)
	require.Equal(t, 600*time.Second, secondNode.anthropicDrainPolicy(ctx).AnthropicDisconnectDrainTimeout(22))

	require.NoError(t, settings.SetAnthropicDisconnectDrainSettings(ctx, &AnthropicDisconnectDrainSettings{Enabled: false, TimeoutSeconds: 180, AccountIDs: []int64{}}))
	after, enabled := s.PrepareAnthropicStreamDrain(ctx)
	require.False(t, enabled)
	require.Zero(t, s.AnthropicStreamDrainTimeout(after, account, model))
	require.Equal(t, 600*time.Second, s.AnthropicStreamDrainTimeout(current, account, model), "accepted requests keep their timeout and leases")
	secondNode.anthropicDrainCache.Load().expires = time.Now().Add(-time.Second)
	require.Zero(t, secondNode.anthropicDrainPolicy(ctx).AnthropicDisconnectDrainTimeout(22))
	require.NoError(t, settings.ResetAnthropicDisconnectDrainSettings(ctx))
	require.Empty(t, repo.values)
	got, err = settings.GetAnthropicDisconnectDrainSettings(ctx)
	require.NoError(t, err)
	require.Equal(t, &AnthropicDisconnectDrainSettings{Enabled: false, TimeoutSeconds: 540, AccountIDs: []int64{33}}, got)
	require.Equal(t, []int64{33}, cfg.Gateway.AnthropicDisconnectDrainAccountIDs)
}

func TestAnthropicDisconnectDrainOnlyExplicitEmptyScopeAppliesToAll(t *testing.T) {
	ctx := t.Context()
	cfg := &config.Config{}
	cfg.Gateway.AnthropicDisconnectDrainEnabled = true
	cfg.Gateway.AnthropicDisconnectDrainTimeoutSeconds = 180
	cfg.Gateway.AnthropicDisconnectDrainAccountIDs = []int64{4}
	repo := &panelRateLimitSettingRepo{}
	s := NewSettingService(repo, cfg)
	require.NoError(t, s.SetAnthropicDisconnectDrainSettings(ctx, &AnthropicDisconnectDrainSettings{Enabled: true, TimeoutSeconds: 1800, AccountIDs: []int64{}}))
	require.Equal(t, 1800*time.Second, s.anthropicDrainPolicy(ctx).AnthropicDisconnectDrainTimeout(123))
	for _, invalid := range []*AnthropicDisconnectDrainSettings{
		nil,
		{Enabled: true, TimeoutSeconds: 1},
		{Enabled: true, TimeoutSeconds: 0, AccountIDs: []int64{}},
		{Enabled: true, TimeoutSeconds: 1801, AccountIDs: []int64{}},
		{Enabled: true, TimeoutSeconds: 1, AccountIDs: []int64{-1, 4}},
		{Enabled: true, TimeoutSeconds: 1, AccountIDs: []int64{0}},
	} {
		err := s.SetAnthropicDisconnectDrainSettings(ctx, invalid)
		require.True(t, infraerrors.IsBadRequest(err))
		require.Equal(t, 1800*time.Second, s.anthropicDrainPolicy(ctx).AnthropicDisconnectDrainTimeout(123))
	}
	require.NoError(t, s.ResetAnthropicDisconnectDrainSettings(ctx))
	require.Zero(t, s.anthropicDrainPolicy(ctx).AnthropicDisconnectDrainTimeout(123))
	require.Equal(t, 180*time.Second, s.anthropicDrainPolicy(ctx).AnthropicDisconnectDrainTimeout(4))
}

func TestAnthropicDisconnectDrainInvalidStoredScopeFailsClosed(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.AnthropicDisconnectDrainEnabled = true
	cfg.Gateway.AnthropicDisconnectDrainTimeoutSeconds = 600
	for _, raw := range []string{"", "null", "{", `{"enabled":true,"timeout_seconds":180}`, `{"enabled":true,"timeout_seconds":180,"account_ids":null}`, `{"enabled":true,"timeout_seconds":180,"account_ids":[0]}`} {
		repo := &panelRateLimitSettingRepo{values: map[string]string{SettingKeyAnthropicDisconnectDrainSettings: raw}}
		s := NewSettingService(repo, cfg)
		_, err := s.GetAnthropicDisconnectDrainSettings(t.Context())
		require.Error(t, err)
		require.Zero(t, s.anthropicDrainPolicy(t.Context()).AnthropicDisconnectDrainTimeout(1))
	}
	repo := &panelRateLimitSettingRepo{getValueErr: errors.New("test DB unavailable")}
	s := NewSettingService(repo, cfg)
	require.Zero(t, s.anthropicDrainPolicy(t.Context()).AnthropicDisconnectDrainTimeout(1))
	require.Zero(t, s.anthropicDrainPolicy(t.Context()).AnthropicDisconnectDrainTimeout(1))
	require.Equal(t, 1, repo.getValueCalls)
}

func TestAnthropicDisconnectDrainSlowReadCannotUndoAdminChange(t *testing.T) {
	for _, reset := range []bool{false, true} {
		repo := &headerTimeoutBarrierRepo{started: make(chan struct{}), release: make(chan struct{})}
		ctx := t.Context()
		s := NewSettingService(repo, nil)
		require.NoError(t, s.SetAnthropicDisconnectDrainSettings(ctx, &AnthropicDisconnectDrainSettings{Enabled: true, TimeoutSeconds: 600, AccountIDs: []int64{}}))
		s.anthropicDrainCache.Load().expires = time.Now().Add(-time.Second)
		repo.blockNext.Store(true)
		refreshed := make(chan time.Duration, 1)
		go func() { refreshed <- s.anthropicDrainPolicy(ctx).AnthropicDisconnectDrainTimeout(1) }()
		select {
		case <-repo.started:
		case <-time.After(time.Second):
			t.Fatal("cache refresh did not start")
		}
		if reset {
			require.NoError(t, s.ResetAnthropicDisconnectDrainSettings(ctx))
		} else {
			require.NoError(t, s.SetAnthropicDisconnectDrainSettings(ctx, &AnthropicDisconnectDrainSettings{Enabled: false, TimeoutSeconds: 300, AccountIDs: []int64{}}))
		}
		close(repo.release)
		require.Zero(t, <-refreshed)
		require.Zero(t, s.anthropicDrainPolicy(ctx).AnthropicDisconnectDrainTimeout(1))
	}
}
