package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/gemini"
	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
)

const GeminiPassthroughExtraKey = "gemini_passthrough"

// IsGeminiAPIKeyPassthroughEnabled only accepts explicit opt-in on native Gemini keys.
// A protocol adapter or a synthesized gateway account cannot opt in on the user's behalf.
func (a *Account) IsGeminiAPIKeyPassthroughEnabled() bool {
	if a == nil || a.Platform != PlatformGemini || a.Type != AccountTypeAPIKey || a.gatewayProtocolSource != nil {
		return false
	}
	enabled, _ := a.Extra[GeminiPassthroughExtraKey].(bool)
	protocol := strings.TrimSpace(a.GetCredential("api_protocol"))
	return enabled && (protocol == "" || protocol == APIProtocolGemini)
}

// Only compatibility requests may change the model, parts, image size or signatures.
func prepareGeminiNativePayload(c *gin.Context, account *Account, model string, body []byte) (string, []byte) {
	if filtered, err := filterEmptyPartsFromGeminiRequest(body); err == nil {
		body = filtered
	}
	if account.Type == AccountTypeAPIKey || account.Type == AccountTypeServiceAccount {
		model = account.GetMappedModel(model)
	}
	body = dropUnsupportedImageSize(c, model, body)
	if !isClaudeModelName(model) {
		body = ensureGeminiFunctionCallThoughtSignatures(body)
	}
	return model, body
}

// Copy end-to-end client fields, including repeated, vendor-specific headers.
// Never forward a gateway credential, trusted proxy identity or connection option.
func geminiPassthroughHeaders(src http.Header) http.Header {
	dst := make(http.Header, len(src))
	for name, values := range src {
		key := strings.ToLower(strings.TrimSpace(name))
		switch key {
		case "authorization", "proxy-authorization", "x-api-key", "api-key", "x-goog-api-key", "cookie", "cookie2", "set-cookie",
			"host", "content-length", "transfer-encoding", "connection", "proxy-connection", "keep-alive", "proxy-authenticate",
			"te", "trailer", "upgrade", "expect", "accept-encoding", "content-encoding",
			"forwarded", "via", "x-real-ip", "true-client-ip", "cf-connecting-ip", "cf-connecting-ipv6", "x-client-ip",
			"x-original-url", "x-rewrite-url", "x-http-method-override", "x-method-override", "x-http-method",
			"x-goog-fieldmask", "x-goog-user-project":
			continue
		}
		if strings.HasPrefix(key, "x-forwarded-") || strings.HasPrefix(key, "x-sub2api-") {
			continue
		}
		for _, v := range values {
			dst.Add(name, v)
		}
	}
	for name, values := range src {
		if strings.EqualFold(name, "Connection") {
			for _, value := range values {
				for _, token := range strings.Split(value, ",") {
					dst.Del(strings.TrimSpace(token))
				}
			}
		}
	}
	return dst
}

func (s *GeminiMessagesCompatService) sendGeminiPassthrough(c *gin.Context, account *Account, req *http.Request, body []byte, model, proxyURL string) (*http.Response, error) {
	if c.Writer.Written() {
		return nil, errors.New("cannot start Gemini passthrough after response commitment")
	}
	if geminiCachedContentBoundFromContext(req.Context()) {
		return nil, s.writeGoogleError(c, http.StatusBadRequest, "Gemini passthrough cannot rewrite the cachedContent reference")
	}
	if requested, _, ok := gemini.ParseModelAction(strings.TrimPrefix(c.Param("modelAction"), "/")); ok && requested != model {
		return nil, s.writeGoogleError(c, http.StatusBadRequest, "Gemini passthrough cannot rewrite the requested model")
	}
	ctx := WithHTTPUpstreamPayloadPreserved(WithHTTPUpstreamRedirectsDisabled(req.Context()))
	// Keep the transport from reapplying account body/header rewrites to this immutable request.
	req = req.WithContext(context.WithValue(ctx, rewrittenRequestCtxKey{}, true))
	req.GetBody = nil // Do not replay a POST, even if the client used an idempotency key.
	if c.Request != nil {
		req.Header = geminiPassthroughHeaders(c.Request.Header)
		query := req.URL.Query()
		for key, values := range c.Request.URL.Query() {
			switch strings.ToLower(key) {
			case "key", "api_key", "apikey", "access_token", "oauth_token", "alt", "$alt", "fields", "$fields", "callback":
				continue // Authentication, response framing and fields needed for billing are gateway-owned.
			}
			query[key] = values
		}
		req.URL.RawQuery = query.Encode()
	}
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Goog-Api-Key", account.GetCredential("api_key"))
	req.Header.Set("Accept-Encoding", "identity")
	if original, ok := pkghttputil.OriginalMessagesPayload(ctx); ok {
		if !bytes.Equal(original.Decoded, body) {
			return nil, s.writeGoogleError(c, http.StatusBadRequest, "Gemini passthrough cannot rewrite the request body")
		}
		if original.Encoding != "" && original.Encoding != "identity" {
			req.Body = io.NopCloser(bytes.NewReader(original.Wire))
			req.ContentLength = int64(len(original.Wire))
			req.Header.Set("Content-Encoding", original.Encoding)
		}
	}
	if account.upstreamRoute != nil {
		// A custom {model} route must also use the original model, never the account alias target.
		route := *account.upstreamRoute
		route.model = model
		view := *account
		view.upstreamRoute = &route
		account = &view
	}
	resp, err := s.doGeminiUpstream(c, account, req, model, proxyURL)
	s.rateLimitService.observeQualityResponse(ctx, account, resp, err)
	if err != nil || resp == nil || resp.Body == nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		InflightReservationFromContext(ctx).HoldUntilExpiry()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			// Preserve account health and ops reporting, without returning a replayable failover error.
			hideRequestQuery(err)
			_ = s.handleUpstreamTransportError(ctx, c, account, err)
		}
		return nil, s.writeGoogleError(c, http.StatusBadGateway, "Gemini passthrough transport failed")
	}
	return resp, nil
}

func (s *GeminiMessagesCompatService) buildGeminiNativeAPIKeyRequest(ctx context.Context, account *Account, body []byte, mappedModel, upstreamAction string, useUpstreamStream bool) (*http.Request, string, error) {
	apiKey := account.GetCredential("api_key")
	if strings.TrimSpace(apiKey) == "" {
		return nil, "", errors.New("gemini api_key not configured")
	}

	baseURL := account.GetGeminiBaseURL(geminicli.AIStudioBaseURL)
	normalizedBaseURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, "", err
	}

	fullURL, err := buildGeminiAIStudioModelActionURL(normalizedBaseURL, mappedModel, upstreamAction, useUpstreamStream)
	if err != nil {
		return nil, "", err
	}

	upstreamReq, err := http.NewRequestWithContext(withOAuth429WireBody(ctx, body), http.MethodPost, fullURL, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("x-goog-api-key", apiKey)
	return upstreamReq, "x-request-id", nil
}
