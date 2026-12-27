package service

import (
	"context"
	"net/http"
	"time"
)

type openAISSEPrimaryEgressKey struct{}

// Mark just this outbound request. Ordinary first attempts and later,
// independently selected routes retain their own proxy fallback policy.
func pinOpenAISSEPrimaryEgress(req *http.Request) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), openAISSEPrimaryEgressKey{}, true))
}

// The transport records a known direct connection as zero. A missing
// observation is distinct from a direct fallback. Per-request proxy leases
// are already part of the recovery route and do not use the static binding.
func openAISSEUnexpectedEgress(account *Account, resp *http.Response) bool {
	if account == nil || !account.IsOpenAI() || account.OpenAIRequestProxyEnabled() || resp == nil || resp.Request == nil {
		return false
	}
	actual, known := resp.Request.Context().Value(openAIResponseEgressKey{}).(int64)
	if !known || actual < 0 {
		return false
	}
	var expected int64
	if account.ProxyID != nil {
		expected = *account.ProxyID
	}
	return actual != expected
}

func (s *OpenAIGatewayService) openAISSEPrimaryEgressAvailable(account *Account, proxyURL string) bool {
	if account.ProxyID == nil || *account.ProxyID == 0 {
		return proxyURL == ""
	}
	p := account.Proxy
	now := time.Now()
	if p == nil || p.ID != *account.ProxyID || !p.IsActive() || p.IsExpired(now) || proxyURL != p.URL() {
		return false
	}
	// Account selection can deliberately admit a quarantined primary when
	// an alternate route exists. A route-bound send cannot use that exception.
	key := openAIProxyStreamCircuitKey{accountID: account.ID, proxyID: p.ID}
	return !s.getOpenAIProxyStreamCircuit().isBlocked(key, now)
}
