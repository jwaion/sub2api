package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAnthropicDisconnectDrainConfig(t *testing.T) {
	const prefix = "GATEWAY_ANTHROPIC_DISCONNECT_DRAIN_"
	const canary = `gateway:
  anthropic_disconnect_drain_enabled: true
  anthropic_disconnect_drain_timeout_seconds: 540
  anthropic_disconnect_drain_account_ids: [101, 102]
`
	for _, tc := range []struct {
		name, yaml, enabled, seconds, ids string
		want101, want103                  int
	}{
		{name: "default disabled"},
		{name: "enabled with default timeout and all accounts", enabled: "true", want101: 180, want103: 180},
		{name: "empty compose env preserves YAML", yaml: canary, want101: 540},
		{name: "env overrides YAML", yaml: canary, enabled: "true", seconds: "600", ids: "102,103", want103: 600},
		{name: "disable canary via env", yaml: canary, enabled: "false"},
		{name: "minimum", enabled: "true", seconds: "1", want101: 1, want103: 1},
		{name: "previous maximum", enabled: "true", seconds: "900", ids: "101", want101: 900},
		{name: "above previous maximum", enabled: "true", seconds: "901", want101: 901, want103: 901},
		{name: "maximum", enabled: "true", seconds: "1800", ids: "101", want101: 1800},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetViperWithJWTSecret(t)
			file := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(file, []byte(tc.yaml), 0600))
			t.Setenv("CONFIG_FILE", file)
			t.Setenv(prefix+"ENABLED", tc.enabled)
			t.Setenv(prefix+"TIMEOUT_SECONDS", tc.seconds)
			t.Setenv(prefix+"ACCOUNT_IDS", tc.ids)
			cfg, err := Load()
			require.NoError(t, err)
			require.Equal(t, time.Duration(tc.want101)*time.Second, cfg.Gateway.AnthropicDisconnectDrainTimeout(101))
			require.Equal(t, time.Duration(tc.want103)*time.Second, cfg.Gateway.AnthropicDisconnectDrainTimeout(103))
			require.Equal(t, 180, cfg.Gateway.StreamDataIntervalTimeout)
		})
	}
}

func TestAnthropicDisconnectDrainRejectsInvalidConfig(t *testing.T) {
	for _, setting := range []string{
		"timeout_seconds: 0", "timeout_seconds: -1", "timeout_seconds: 1801", "timeout_seconds: 20.5",
		"account_ids: [101, 0]", "account_ids: [-1]", "account_ids: [101.5]",
	} {
		t.Run(setting, func(t *testing.T) {
			resetViperWithJWTSecret(t)
			file := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(file, []byte("gateway:\n  anthropic_disconnect_drain_"+setting+"\n"), 0600))
			t.Setenv("CONFIG_FILE", file)
			_, err := Load()
			require.ErrorContains(t, err, "anthropic_disconnect_drain_")
		})
	}
}
