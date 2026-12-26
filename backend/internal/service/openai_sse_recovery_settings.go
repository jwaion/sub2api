package service

import (
	"context"
	"strconv"
	"time"
)

// OpenAISSERecoverySettings controls native Responses SSE only. Keep the saved
// subordinate switches intact while the master switch is off.
type OpenAISSERecoverySettings struct {
	Enabled            bool `json:"openai_sse_recovery_enabled"`
	PreciseEnabled     bool `json:"openai_sse_recovery_precise_enabled"`
	LossyEnabled       bool `json:"openai_sse_recovery_lossy_enabled"`
	NextTurnEnabled    bool `json:"openai_sse_recovery_next_turn_enabled"`
	CrossThreadEnabled bool `json:"openai_sse_recovery_cross_thread_enabled"`
	TTLHours           int  `json:"openai_sse_recovery_ttl_hours"`
}

const (
	DefaultOpenAISSERecoveryTTLHours = 24
	MaxOpenAISSERecoveryTTLHours     = 168
)

func OpenAISSERecoverySettingKeys() []string {
	return []string{
		SettingKeyOpenAISSERecoveryEnabled,
		SettingKeyOpenAISSERecoveryPreciseEnabled,
		SettingKeyOpenAISSERecoveryLossyEnabled,
		SettingKeyOpenAISSERecoveryNextTurnEnabled,
		SettingKeyOpenAISSERecoveryCrossThreadEnabled,
		SettingKeyOpenAISSERecoveryTTLHours,
	}
}

func parseOpenAISSERecoverySettings(values map[string]string) OpenAISSERecoverySettings {
	// Older installations lack these rows. Only a literal "true" can enable
	// lossy recovery, and malformed switches fail closed.
	defaultOn := func(key string) bool {
		v, ok := values[key]
		return !ok || v == "true"
	}
	hours, _ := strconv.Atoi(values[SettingKeyOpenAISSERecoveryTTLHours])
	return OpenAISSERecoverySettings{
		Enabled:            defaultOn(SettingKeyOpenAISSERecoveryEnabled),
		PreciseEnabled:     defaultOn(SettingKeyOpenAISSERecoveryPreciseEnabled),
		LossyEnabled:       values[SettingKeyOpenAISSERecoveryLossyEnabled] == "true",
		NextTurnEnabled:    defaultOn(SettingKeyOpenAISSERecoveryNextTurnEnabled),
		CrossThreadEnabled: defaultOn(SettingKeyOpenAISSERecoveryCrossThreadEnabled),
		TTLHours:           boundedIntOrDefault(hours, 1, MaxOpenAISSERecoveryTTLHours, DefaultOpenAISSERecoveryTTLHours),
	}
}

func (p OpenAISSERecoverySettings) writeTo(values map[string]string) {
	values[SettingKeyOpenAISSERecoveryEnabled] = strconv.FormatBool(p.Enabled)
	values[SettingKeyOpenAISSERecoveryPreciseEnabled] = strconv.FormatBool(p.PreciseEnabled)
	values[SettingKeyOpenAISSERecoveryLossyEnabled] = strconv.FormatBool(p.LossyEnabled)
	values[SettingKeyOpenAISSERecoveryNextTurnEnabled] = strconv.FormatBool(p.NextTurnEnabled)
	values[SettingKeyOpenAISSERecoveryCrossThreadEnabled] = strconv.FormatBool(p.CrossThreadEnabled)
	values[SettingKeyOpenAISSERecoveryTTLHours] = strconv.Itoa(p.TTLHours)
}

type cachedOpenAISSERecoverySettings struct {
	policy  OpenAISSERecoverySettings
	expires time.Time
}

// GetOpenAISSERecoverySettings reads the switches as one snapshot. Saves on
// this node invalidate it immediately. Other nodes refresh within five seconds.
func (s *SettingService) GetOpenAISSERecoverySettings(ctx context.Context) OpenAISSERecoverySettings {
	if s == nil || s.settingRepo == nil {
		return parseOpenAISSERecoverySettings(nil)
	}
	for {
		if p := s.openAISSERecoveryCache.Load(); p != nil && time.Now().Before(p.expires) {
			return p.policy
		}
		_, _, _ = s.openAISSERecoveryRefresh.Do(SettingKeyOpenAISSERecoveryEnabled, func() (any, error) {
			old := s.openAISSERecoveryCache.Load()
			if old != nil && time.Now().Before(old.expires) {
				return nil, nil
			}
			dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			values, err := s.settingRepo.GetMultiple(dbCtx, OpenAISSERecoverySettingKeys())
			ttl := 5 * time.Second
			policy := parseOpenAISSERecoverySettings(values)
			if err != nil {
				// An unavailable store must not restore disabled options or
				// continue using a stale opt-in to lossy recovery.
				policy = OpenAISSERecoverySettings{TTLHours: DefaultOpenAISSERecoveryTTLHours}
				ttl = time.Second
			}
			// Do not overwrite the invalidation marker of a concurrent save.
			s.openAISSERecoveryCache.CompareAndSwap(old, &cachedOpenAISSERecoverySettings{policy: policy, expires: time.Now().Add(ttl)})
			return nil, nil
		})
	}
}
