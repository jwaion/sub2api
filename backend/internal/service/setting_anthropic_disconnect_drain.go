package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const anthropicDrainSettingsTTL = 30 * time.Second

// The three fields are saved as one settings row. A partial write must never
// turn a restricted list into permission to drain every account.
type AnthropicDisconnectDrainSettings struct {
	Enabled        bool    `json:"enabled"`
	TimeoutSeconds int     `json:"timeout_seconds"`
	AccountIDs     []int64 `json:"account_ids"`
	Overridden     bool    `json:"overridden"`
}

func deploymentAnthropicDrainSettings(cfg *config.Config) *AnthropicDisconnectDrainSettings {
	v := &AnthropicDisconnectDrainSettings{TimeoutSeconds: 180, AccountIDs: []int64{}}
	if cfg != nil {
		g := &cfg.Gateway
		v.Enabled = g.AnthropicDisconnectDrainEnabled
		if g.AnthropicDisconnectDrainTimeoutSeconds > 0 {
			v.TimeoutSeconds = g.AnthropicDisconnectDrainTimeoutSeconds
		}
		v.AccountIDs = append(v.AccountIDs, g.AnthropicDisconnectDrainAccountIDs...)
	}
	return v
}

func (v *AnthropicDisconnectDrainSettings) validate() error {
	const reason = "INVALID_ANTHROPIC_DISCONNECT_DRAIN_SETTINGS"
	if v == nil || v.TimeoutSeconds < 1 || v.TimeoutSeconds > config.MaxAnthropicDisconnectDrainTimeoutSeconds {
		return infraerrors.BadRequest(reason, fmt.Sprintf("timeout_seconds must be between 1 and %d", config.MaxAnthropicDisconnectDrainTimeoutSeconds))
	}
	if v.AccountIDs == nil {
		return infraerrors.BadRequest(reason, "account_ids must be an explicit array")
	}
	for _, id := range v.AccountIDs {
		if id <= 0 {
			return infraerrors.BadRequest(reason, "account_ids must contain only positive integers")
		}
	}
	return nil
}

// Admin reads bypass the local traffic cache. Only a missing key means
// inherit the deployment settings, including an explicit deployment opt-in.
func (s *SettingService) GetAnthropicDisconnectDrainSettings(ctx context.Context) (*AnthropicDisconnectDrainSettings, error) {
	if s.settingRepo == nil {
		return deploymentAnthropicDrainSettings(s.cfg), nil
	}
	value, err := s.settingRepo.GetValue(ctx, SettingKeyAnthropicDisconnectDrainSettings)
	if errors.Is(err, ErrSettingNotFound) {
		return deploymentAnthropicDrainSettings(s.cfg), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Anthropic disconnect settings: %w", err)
	}
	var v AnthropicDisconnectDrainSettings
	if json.Unmarshal([]byte(value), &v) != nil || v.validate() != nil {
		return nil, errors.New("invalid stored Anthropic disconnect settings")
	}
	v.Overridden = true
	return &v, nil
}

func (s *SettingService) SetAnthropicDisconnectDrainSettings(ctx context.Context, settings *AnthropicDisconnectDrainSettings) error {
	if err := settings.validate(); err != nil {
		return err
	}
	v := *settings
	v.Overridden = true
	v.AccountIDs = slices.Clone(settings.AccountIDs)
	slices.Sort(v.AccountIDs)
	v.AccountIDs = slices.Compact(v.AccountIDs)
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.anthropicDrainWriteMu.Lock()
	defer s.anthropicDrainWriteMu.Unlock()
	if err = s.settingRepo.Set(ctx, SettingKeyAnthropicDisconnectDrainSettings, string(data)); err != nil {
		return err
	}
	s.anthropicDrainCache.Store(newAnthropicDrainPolicy(&v, anthropicDrainSettingsTTL))
	return nil
}

func (s *SettingService) ResetAnthropicDisconnectDrainSettings(ctx context.Context) error {
	s.anthropicDrainWriteMu.Lock()
	defer s.anthropicDrainWriteMu.Unlock()
	if err := s.settingRepo.Delete(ctx, SettingKeyAnthropicDisconnectDrainSettings); err != nil {
		return err
	}
	s.anthropicDrainCache.Store(newAnthropicDrainPolicy(deploymentAnthropicDrainSettings(s.cfg), anthropicDrainSettingsTTL))
	return nil
}

type cachedAnthropicDrainPolicy struct {
	gateway config.GatewayConfig
	expires time.Time
}

func newAnthropicDrainPolicy(v *AnthropicDisconnectDrainSettings, ttl time.Duration) *cachedAnthropicDrainPolicy {
	return &cachedAnthropicDrainPolicy{
		gateway: config.GatewayConfig{
			AnthropicDisconnectDrainEnabled:        v.Enabled,
			AnthropicDisconnectDrainTimeoutSeconds: v.TimeoutSeconds,
			AnthropicDisconnectDrainAccountIDs:     v.AccountIDs,
		},
		expires: time.Now().Add(ttl),
	}
}

func (s *SettingService) anthropicDrainPolicy(ctx context.Context) *config.GatewayConfig {
	cached := s.anthropicDrainCache.Load()
	if cached != nil && time.Now().Before(cached.expires) {
		return &cached.gateway
	}
	_, _, _ = s.anthropicDrainRefresh.Do(SettingKeyAnthropicDisconnectDrainSettings, func() (any, error) {
		old := s.anthropicDrainCache.Load()
		if old != nil && time.Now().Before(old.expires) {
			return nil, nil
		}
		dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		v, err := s.GetAnthropicDisconnectDrainSettings(dbCtx)
		ttl := anthropicDrainSettingsTTL
		if err != nil {
			// Do not enable unconfirmed spending or broaden a canary scope.
			slog.Warn("gateway.anthropic_drain_settings_unavailable", "error", err)
			v = deploymentAnthropicDrainSettings(nil)
			ttl = 5 * time.Second
		}
		// A concurrent successful save/reset always beats an older DB read.
		s.anthropicDrainCache.CompareAndSwap(old, newAnthropicDrainPolicy(v, ttl))
		return nil, nil
	})
	return &s.anthropicDrainCache.Load().gateway
}
