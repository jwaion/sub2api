//go:build unit

package service

import (
	"net/http"
	"net/http/httptrace"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAISSERecoveryEgressObservation(t *testing.T) {
	_, account, backup := runtimeChainFixture(false)
	req, err := http.NewRequest(http.MethodPost, "https://example.invalid/v1/responses", nil)
	require.NoError(t, err)
	observed := func(id int64) bool {
		return openAISSEUnexpectedEgress(account, markOpenAIResponseEgress(&http.Response{}, req, id))
	}
	require.False(t, openAISSEUnexpectedEgress(account, nil))
	require.False(t, openAISSEUnexpectedEgress(account, &http.Response{Request: req}))
	require.False(t, observed(account.Proxy.ID))
	require.True(t, observed(backup.ID))
	require.True(t, observed(0), "direct fallback is an explicit change of route")
	account.Extra = map[string]any{OpenAIProxyModeKey: OpenAIProxyModeRequest}
	require.False(t, observed(backup.ID), "a request proxy lease has its own route identity")
	account.Extra, account.Proxy, account.ProxyID = nil, nil, nil
	require.False(t, observed(0))
}

func TestOpenAISSERecoveryEgressBlocksFallbackOnlyForPinnedSend(t *testing.T) {
	for _, mode := range []string{FallbackModeDirect, FallbackModeProxy} {
		t.Run(mode, func(t *testing.T) {
			s, account, backup := runtimeChainFixture(false)
			account.Proxy.FallbackMode = mode
			alternate := backup.URL()
			if mode == FallbackModeDirect {
				alternate = ""
			}
			var attempts []string
			s.httpUpstream = &runtimeFallbackUpstream{do: func(r *http.Request, proxy string, _ int64, _ int) (*http.Response, error) {
				attempts = append(attempts, proxy)
				if proxy == account.Proxy.URL() {
					return runtimeChainRefused(r)
				}
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
			}}
			// Give both paths a pre-connect trace even when no fallback is enabled.
			ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{GetConn: func(string) {}})
			send := func(pinned bool) (*http.Response, error) {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1/responses", strings.NewReader("payload"))
				require.NoError(t, err)
				if pinned {
					req = pinOpenAISSEPrimaryEgress(req)
				}
				return s.doOpenAIUpstream(req, account.Proxy.URL(), account)
			}
			resp, err := send(false)
			require.NoError(t, err)
			require.True(t, openAISSEUnexpectedEgress(account, resp))
			require.Equal(t, []string{account.Proxy.URL(), alternate}, attempts)

			attempts = nil
			_, err = send(true)
			require.ErrorIs(t, err, syscall.ECONNREFUSED)
			require.Equal(t, []string{account.Proxy.URL()}, attempts)
		})
	}
}

func TestOpenAISSERecoveryEgressDoesNotForceUnavailablePrimary(t *testing.T) {
	for _, reason := range []string{"quarantined", "disabled", "expired", "missing", "changed"} {
		t.Run(reason, func(t *testing.T) {
			s, account, backup := runtimeChainFixture(reason == "quarantined")
			url := account.Proxy.URL()
			switch reason {
			case "disabled":
				account.Proxy.Status = StatusDisabled
			case "expired":
				past := time.Now().Add(-time.Hour)
				account.Proxy.ExpiresAt = &past
			case "missing":
				account.Proxy, url = nil, ""
			case "changed":
				url = backup.URL()
			}
			s.httpUpstream = &runtimeFallbackUpstream{do: func(*http.Request, string, int64, int) (*http.Response, error) {
				t.Fatal("no network attempt is permitted on an unavailable pinned route")
				return nil, nil
			}}
			req, err := http.NewRequest(http.MethodPost, "https://example.invalid/v1/responses", strings.NewReader("payload"))
			require.NoError(t, err)
			_, err = s.doOpenAIUpstream(pinOpenAISSEPrimaryEgress(req), url, account)
			require.True(t, IsOpenAITurnAdmissionError(err))
			if reason == "quarantined" {
				require.True(t, s.getOpenAIProxyStreamCircuit().isBlocked(circuitTestKey(account.ID, *account.ProxyID), time.Now()))
			}
		})
	}
}

func TestOpenAISSERecoveryEgressChangedDuringForward(t *testing.T) {
	for _, tc := range []struct{ name, event string }{
		{"admission", sseAdmissionEvent},
		{"encrypted", encryptedSSERetryFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newFrameGuardService(nil, true, 0)
			_, route, _ := runtimeChainFixture(false)
			account := newStreamLineageHTTPAccount()
			account.ProxyID, account.Proxy = route.ProxyID, route.Proxy
			account.Proxy.FallbackMode = FallbackModeDirect
			var attempts []string
			s.httpUpstream = &runtimeFallbackUpstream{do: func(r *http.Request, proxy string, _ int64, _ int) (*http.Response, error) {
				attempts = append(attempts, proxy)
				if proxy == account.Proxy.URL() {
					return runtimeChainRefused(r)
				}
				return newStreamLineageSSEResponse(encryptedSSERetryEvent(tc.event)), nil
			}}
			c, _ := newStreamLineageTestContext("changed-route")
			_, err := s.Forward(t.Context(), c, account, []byte(streamLineageTestBody))
			require.Error(t, err)
			var failover *UpstreamFailoverError
			require.NotErrorAs(t, err, &failover)
			require.Equal(t, []string{account.Proxy.URL(), ""}, attempts)
			raw, _ := c.Get(OpsUpstreamErrorsKey)
			events, _ := raw.([]*OpsUpstreamErrorEvent)
			require.NotEmpty(t, events)
			d := events[len(events)-1].SSERecovery
			require.NotNil(t, d)
			require.Equal(t, "route_changed", d.Reason)
			require.False(t, d.NextTurnRecorded)
		})
	}
}
