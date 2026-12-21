//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type receiptReviewUpstream struct {
	service.HTTPUpstream
	calls   int
	partial bool
}

func (r *receiptReviewUpstream) Do(req *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	r.calls++
	body := "data: {\"error\":{\"code\":429,\"message\":\"busy\"}}\n\ndata: [DONE]\n\n"
	if r.partial {
		body = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"text\"}\n\n" + body
	}
	resp := &http.Response{Request: req, StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}, "X-Oneapi-Request-Id": {"2026010203040512345678901234567AbCdEfGh"}, "X-New-Api-Version": {"v1"}}, Body: io.NopCloser(strings.NewReader(body))}
	if observe := service.ObservePerRequestUpstream(req, accountID); observe != nil {
		observe(resp)
	}
	return resp, nil
}

type httpReceiptBilling struct {
	httpDeliveryBilling
	direct bool
}

func (r *httpReceiptBilling) ApplyUsage(context.Context, *service.UsageBillingCommand, *service.UsageLog) (*service.UsageBillingRecovery, error) {
	r.direct = true
	return &service.UsageBillingRecovery{}, nil
}
func (*httpReceiptBilling) ClaimNewAPIReviews(context.Context) ([]service.NewAPIReceiptJob, error) {
	return nil, nil
}
func (*httpReceiptBilling) SaveNewAPIReviews(context.Context, []service.NewAPIReceiptJob) error {
	return nil
}

func TestReceiptReviewChatCompletionsHTTP(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(map[bool]string{false: "failed before output", true: "partial output"}[partial], func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Default.RateMultiplier = 1
			groupID := int64(72)
			price := 0.0675
			group := &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive, Hydrated: true, RateMultiplier: 1,
				ModelPricing: []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"model-any"}, BillingMode: service.BillingModePerRequest, PerRequestPrice: &price}}}
			account := service.Account{ID: 61, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{groupID},
				Credentials: map[string]any{"api_key": "synthetic", "base_url": "https://receipt.example"}, Extra: map[string]any{"openai_responses_supported": true}}
			accounts := &openAIWSUsageHandlerAccountRepoStub{account: account}
			billing := &httpReceiptBilling{}
			up := &receiptReviewUpstream{partial: partial}
			cache := service.NewBillingCacheService(newHandlerInflightCache(100), nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(cache.Stop)
			slots := service.NewConcurrencyService(&concurrencyCacheMock{
				acquireUserSlotFn:    func(context.Context, int64, int, string) (bool, error) { return true, nil },
				acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
			})
			rates := service.NewBillingService(cfg, nil)
			gateway := service.NewOpenAIGatewayService(accounts, nil, &openAIWSUsageHandlerUsageLogRepoStub{}, billing, nil, nil, nil, nil, cfg, nil, slots, rates, nil, nil, up, &service.DeferredService{}, nil, nil, service.NewModelPricingResolver(nil, rates), nil, nil, nil, nil)
			t.Cleanup(gateway.CloseOpenAIWSPool)
			h := &OpenAIGatewayHandler{gatewayService: gateway, cfg: cfg, billingCacheService: cache, apiKeyService: &service.APIKeyService{}, concurrencyHelper: NewConcurrencyHelper(slots, SSEPingFormatNone, 0)}
			key := &service.APIKey{ID: 11, UserID: 12, GroupID: &groupID, Group: group, User: &service.User{ID: 12, Status: service.StatusActive, Balance: 100}}
			router := gin.New()
			router.Use(middleware.ClientRequestID(), InboundEndpointMiddleware(), func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), key)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: key.UserID, Concurrency: 1})
				c.Next()
			})
			router.POST("/v1/chat/completions", h.ChatCompletions)
			req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"model-any","stream":true,"messages":[{"role":"user","content":"test"}]}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, 1, up.calls, rec.Body.String())
			if partial {
				require.Equal(t, 200, rec.Code)
				require.True(t, billing.direct)
				require.Nil(t, billing.event)
				return
			}
			require.Equal(t, 502, rec.Code, rec.Body.String())
			require.False(t, billing.direct)
			require.NotNil(t, billing.event)
			audit := billing.event.Usage.ProcurementCostSnapshot.PerRequestZeroUsage
			require.Equal(t, "review_pending", audit.Decision)
			require.Len(t, audit.Attempts, 1)
			require.Equal(t, price, billing.event.Command.BalanceCost)
			require.NotEmpty(t, billing.event.Command.ReviewAccountFingerprint)
		})
	}
}
