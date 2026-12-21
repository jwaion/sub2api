package service

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"time"
)

var newAPIRequestIDPattern = regexp.MustCompile(`^[0-9]{14}[A-Za-z0-9]{16,64}$`)

func newAPIResponseID(headers http.Header) string {
	ids := headers.Values("X-Oneapi-Request-Id")
	if len(ids) != 1 || headers.Get("X-New-Api-Version") == "" || !newAPIRequestIDPattern.MatchString(ids[0]) {
		return ""
	}
	return ids[0]
}

// Keep the lookup away from the remaining settlement budget. A slow DNS
// resolver can outlive the timeout; hold the slot until it really returns.
var newAPIReceiptSlots = make(chan struct{}, 4)

func (s perRequestVerifier) lookup(ctx context.Context, a *Account, site, model, path string, e perRequestEvidence) string {
	if s.httpUpstream == nil || s.validate == nil || ctx.Err() != nil {
		return "unknown"
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 3*time.Second {
		return "unknown"
	}
	select {
	case newAPIReceiptSlots <- struct{}{}:
	default:
		return "unknown"
	}
	checkCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	results := make(chan string, 1)
	go func() {
		defer func() { <-newAPIReceiptSlots }()
		body, _ := s.fetchNewAPIReceipts(checkCtx, a, site)
		results <- newAPIReceiptStatus(body, e.requestID, model, path, e.started, e.ended, e.stream)
	}()
	select {
	case status := <-results:
		if checkCtx.Err() == nil {
			return status
		}
	case <-checkCtx.Done():
	}
	return "unknown"
}

func (s perRequestVerifier) fetchNewAPIReceipts(ctx context.Context, account *Account, site string) ([]byte, int) {
	if _, err := s.validate(site); err != nil {
		return nil, 0
	}
	proxy := ""
	if account.ProxyID != nil {
		if account.Proxy == nil || account.Proxy.ID != *account.ProxyID {
			return nil, 0
		}
		proxy = account.Proxy.URL()
	}
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamPublicHostsOnly(ctx))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, site+"/api/log/token", nil)
	if err != nil {
		return nil, 0
	}
	req.Header.Set("Authorization", "Bearer "+account.GetCredential("api_key"))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Sub2API-Upstream-Probe/1.0")
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	if err != nil || resp == nil || resp.Body == nil {
		return nil, 0
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode
	}
	const limit = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, 0
	}
	return body, resp.StatusCode
}
