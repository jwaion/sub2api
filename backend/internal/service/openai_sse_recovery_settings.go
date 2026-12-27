package service

import (
	"context"
	"strconv"
	"time"
)

// OpenAISSERecoverySettings keeps SSE and admission recovery in one snapshot.
// Each has an independent master switch and retains its subordinate settings.
type OpenAISSERecoverySettings struct {
	Enabled                     bool `json:"openai_sse_recovery_enabled"`
	PreciseEnabled              bool `json:"openai_sse_recovery_precise_enabled"`
	LossyEnabled                bool `json:"openai_sse_recovery_lossy_enabled"`
	NextTurnEnabled             bool `json:"openai_sse_recovery_next_turn_enabled"`
	CrossThreadEnabled          bool `json:"openai_sse_recovery_cross_thread_enabled"`
	TTLHours                    int  `json:"openai_sse_recovery_ttl_hours"`
	RedactedEnabled             bool `json:"openai_sse_recovery_redacted_enabled"`
	SuspectEnabled              bool `json:"openai_sse_recovery_suspect_enabled"`
	SuspectTTLMinutes           int  `json:"openai_sse_recovery_suspect_ttl_minutes"`
	EnhancedOutputEnabled       bool `json:"openai_sse_recovery_enhanced_output_enabled"`
	AdmissionEnabled            bool `json:"openai_admission_recovery_enabled"`
	AdmissionSameAccountEnabled bool `json:"openai_admission_recovery_same_account_enabled"`
	AdmissionFailoverEnabled    bool `json:"openai_admission_recovery_failover_enabled"`
	AdmissionDelayMS            int  `json:"openai_admission_recovery_delay_ms"`
}

const (
	DefaultOpenAISSERecoveryTTLHours          = 24
	MaxOpenAISSERecoveryTTLHours              = 168
	DefaultOpenAISSERecoverySuspectTTLMinutes = 10
	MaxOpenAISSERecoverySuspectTTLMinutes     = 30
	DefaultOpenAIAdmissionRecoveryDelayMS     = 500
	MaxOpenAIAdmissionRecoveryDelayMS         = 3000
)

func OpenAISSERecoverySettingKeys() []string {
	return []string{
		SettingKeyOpenAISSERecoveryEnabled,
		SettingKeyOpenAISSERecoveryPreciseEnabled,
		SettingKeyOpenAISSERecoveryLossyEnabled,
		SettingKeyOpenAISSERecoveryNextTurnEnabled,
		SettingKeyOpenAISSERecoveryCrossThreadEnabled,
		SettingKeyOpenAISSERecoveryTTLHours,
		SettingKeyOpenAISSERecoveryRedactedEnabled,
		SettingKeyOpenAISSERecoverySuspectEnabled,
		SettingKeyOpenAISSERecoverySuspectTTLMinutes,
		SettingKeyOpenAISSERecoveryEnhancedOutputEnabled,
		SettingKeyOpenAIAdmissionRecoveryEnabled,
		SettingKeyOpenAIAdmissionRecoverySameAccountEnabled,
		SettingKeyOpenAIAdmissionRecoveryFailoverEnabled,
		SettingKeyOpenAIAdmissionRecoveryDelayMS,
	}
}

func parseOpenAISSERecoverySettings(values map[string]string) OpenAISSERecoverySettings {
	// Older installations lack these rows. Malformed switches fail closed.
	defaultOn := func(key string) bool {
		v, ok := values[key]
		return !ok || v == "true"
	}
	// An explicit zero delay is valid. Missing or malformed values use the default.
	readInt := func(key string, minValue, maxValue, fallback int) int {
		v, err := strconv.Atoi(values[key])
		if err != nil {
			return fallback
		}
		return boundedIntOrDefault(v, minValue, maxValue, fallback)
	}
	return OpenAISSERecoverySettings{
		Enabled:                     defaultOn(SettingKeyOpenAISSERecoveryEnabled),
		PreciseEnabled:              defaultOn(SettingKeyOpenAISSERecoveryPreciseEnabled),
		LossyEnabled:                values[SettingKeyOpenAISSERecoveryLossyEnabled] == "true",
		NextTurnEnabled:             defaultOn(SettingKeyOpenAISSERecoveryNextTurnEnabled),
		CrossThreadEnabled:          defaultOn(SettingKeyOpenAISSERecoveryCrossThreadEnabled),
		TTLHours:                    readInt(SettingKeyOpenAISSERecoveryTTLHours, 1, MaxOpenAISSERecoveryTTLHours, DefaultOpenAISSERecoveryTTLHours),
		RedactedEnabled:             defaultOn(SettingKeyOpenAISSERecoveryRedactedEnabled),
		SuspectEnabled:              values[SettingKeyOpenAISSERecoverySuspectEnabled] == "true",
		SuspectTTLMinutes:           readInt(SettingKeyOpenAISSERecoverySuspectTTLMinutes, 1, MaxOpenAISSERecoverySuspectTTLMinutes, DefaultOpenAISSERecoverySuspectTTLMinutes),
		EnhancedOutputEnabled:       defaultOn(SettingKeyOpenAISSERecoveryEnhancedOutputEnabled),
		AdmissionEnabled:            values[SettingKeyOpenAIAdmissionRecoveryEnabled] == "true",
		AdmissionSameAccountEnabled: defaultOn(SettingKeyOpenAIAdmissionRecoverySameAccountEnabled),
		AdmissionFailoverEnabled:    defaultOn(SettingKeyOpenAIAdmissionRecoveryFailoverEnabled),
		AdmissionDelayMS:            readInt(SettingKeyOpenAIAdmissionRecoveryDelayMS, 0, MaxOpenAIAdmissionRecoveryDelayMS, DefaultOpenAIAdmissionRecoveryDelayMS),
	}
}

func (p OpenAISSERecoverySettings) writeTo(values map[string]string) {
	values[SettingKeyOpenAISSERecoveryEnabled] = strconv.FormatBool(p.Enabled)
	values[SettingKeyOpenAISSERecoveryPreciseEnabled] = strconv.FormatBool(p.PreciseEnabled)
	values[SettingKeyOpenAISSERecoveryLossyEnabled] = strconv.FormatBool(p.LossyEnabled)
	values[SettingKeyOpenAISSERecoveryNextTurnEnabled] = strconv.FormatBool(p.NextTurnEnabled)
	values[SettingKeyOpenAISSERecoveryCrossThreadEnabled] = strconv.FormatBool(p.CrossThreadEnabled)
	values[SettingKeyOpenAISSERecoveryTTLHours] = strconv.Itoa(p.TTLHours)
	values[SettingKeyOpenAISSERecoveryRedactedEnabled] = strconv.FormatBool(p.RedactedEnabled)
	values[SettingKeyOpenAISSERecoverySuspectEnabled] = strconv.FormatBool(p.SuspectEnabled)
	values[SettingKeyOpenAISSERecoverySuspectTTLMinutes] = strconv.Itoa(p.SuspectTTLMinutes)
	values[SettingKeyOpenAISSERecoveryEnhancedOutputEnabled] = strconv.FormatBool(p.EnhancedOutputEnabled)
	values[SettingKeyOpenAIAdmissionRecoveryEnabled] = strconv.FormatBool(p.AdmissionEnabled)
	values[SettingKeyOpenAIAdmissionRecoverySameAccountEnabled] = strconv.FormatBool(p.AdmissionSameAccountEnabled)
	values[SettingKeyOpenAIAdmissionRecoveryFailoverEnabled] = strconv.FormatBool(p.AdmissionFailoverEnabled)
	values[SettingKeyOpenAIAdmissionRecoveryDelayMS] = strconv.Itoa(p.AdmissionDelayMS)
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
				// An unreadable store must not enable either recovery path.
				policy = OpenAISSERecoverySettings{
					TTLHours:          DefaultOpenAISSERecoveryTTLHours,
					SuspectTTLMinutes: DefaultOpenAISSERecoverySuspectTTLMinutes,
					AdmissionDelayMS:  DefaultOpenAIAdmissionRecoveryDelayMS,
				}
				ttl = time.Second
			}
			// Do not overwrite the invalidation marker of a concurrent save.
			s.openAISSERecoveryCache.CompareAndSwap(old, &cachedOpenAISSERecoverySettings{policy: policy, expires: time.Now().Add(ttl)})
			return nil, nil
		})
	}
}
