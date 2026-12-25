//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type loginExemptionReadError struct{ SettingRepository }

func (r loginExemptionReadError) GetValue(ctx context.Context, key string) (string, error) {
	if key == SettingKeyTurnstileLoginExemptThreshold {
		return "", errors.New("fixture threshold unavailable")
	}
	return r.SettingRepository.GetValue(ctx, key)
}

func TestLoginExemptionPreservesRequiredVerification(t *testing.T) {
	const email = "member@example.invalid"
	for _, scenario := range []string{"required", "read_error", "missing_secret", "missing_verifier"} {
		t.Run(scenario, func(t *testing.T) {
			opts := turnstileLoginSettings(map[string]string{SettingKeyTurnstileLoginExemptThreshold: "100"})
			if scenario == "missing_secret" {
				delete(opts, SettingKeyTurnstileSecretKey)
			}
			svc, spy := newAuthServiceForLoginExemptionTest(opts, map[string]*User{email: {ID: 4, Email: email, TotalRecharged: 150}})
			expected := ErrTurnstileVerificationFailed
			switch scenario {
			case "required":
				svc.cfg.Turnstile.Required = true
			case "read_error":
				svc.settingService.settingRepo = loginExemptionReadError{svc.settingService.settingRepo}
			case "missing_secret":
				expected = ErrTurnstileNotConfigured
			case "missing_verifier":
				svc.turnstileService = nil
				expected = ErrTurnstileNotConfigured
			}
			require.ErrorIs(t, svc.VerifyCaptchaForLogin(t.Context(), CaptchaProof{}, "127.0.0.1", email), expected)
			require.Zero(t, spy.called)
			if scenario == "required" || scenario == "read_error" {
				require.NoError(t, svc.VerifyCaptchaForLogin(t.Context(), CaptchaProof{TurnstileToken: "fixture-proof"}, "127.0.0.1", email))
				require.Equal(t, 1, spy.called)
			}
		})
	}
}
