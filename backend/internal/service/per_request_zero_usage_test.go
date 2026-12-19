package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestPerRequestSettlementAcrossGateways(t *testing.T) {
	const (
		site      = "https://provider.example"
		model     = "flat-model"
		failed    = `{"error":{"code":429,"message":"busy"}}`
		success   = `{"choices":[{"message":{"content":"hello"},"finish_reason":"stop"}]}`
		partial   = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\ndata: {\"type\":\"response.failed\"}\n\n"
		claude    = "event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"failed\"}}\n\n"
		google    = "data: {\"error\":{\"code\":429,\"status\":\"RESOURCE_EXHAUSTED\"}}\n\n"
		responses = "data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\"}}\n\n"
	)
	for _, tc := range []struct {
		name, platform, path, body, mode, amount string
		waive, freeSupplier                      bool
	}{
		{"gemini blocked", PlatformGemini, "/v1beta/models/flat-model:generateContent", failed, "verified_only", "0", true, true},
		{"gemini stream", PlatformGemini, "/v1beta/models/flat-model:streamGenerateContent", google, "verified_only", "0", true, true},
		{"messages stream", PlatformAnthropic, "/v1/messages", claude, "verified_only", "0", true, true},
		{"messages", PlatformAnthropic, "/v1/messages", failed, "verified_only", "0", true, true},
		{"chat", PlatformOpenAI, "/v1/chat/completions", failed, "verified_only", "0", true, true},
		{"responses stream", PlatformOpenAI, "/v1/responses", responses, "verified_only", "0", true, true},
		{"partial", PlatformOpenAI, "/v1/responses", partial, "verified_only", "0", false, false},
		{"success with zero usage", PlatformOpenAI, "/v1/chat/completions", success, "verified_only", "0", false, false},
		{"successful empty", PlatformOpenAI, "/v1/chat/completions", `{"choices":[{"message":{},"finish_reason":"stop"}]}`, "verified_only", "0", false, false},
		{"positive debit", PlatformAnthropic, "/v1/messages", failed, "verified_only", "0.02", false, false},
		{"no receipt", PlatformOpenAI, "/v1/responses", failed, "verified_only", "", false, false},
		{"untrusted origin", PlatformGemini, "/v1beta/models/flat-model:generateContent", failed, "verified_only", "0", false, false},
		{"outbound echo", PlatformOpenAI, "/v1/responses", failed, "verified_only", "0", false, false},
		{"recovered retry", PlatformAnthropic, "/v1/messages", failed, "verified_only", "0", false, false},
		{"client cancel", PlatformOpenAI, "/v1/responses", responses, "verified_only", "0", false, false},
		{"premature header", PlatformOpenAI, "/v1/responses", responses, "verified_only", "0", false, false},
		{"cache protected", PlatformAnthropic, "/v1/messages", failed, "always_free", "0", false, false},
		{"site absorbs unverified", PlatformAnthropic, "/v1/messages", failed, "zero_text", "", true, false},
		{"known charge", PlatformOpenAI, "/v1/chat/completions", failed, "zero_text", "0.02", false, false},
		{"partial protected", PlatformOpenAI, "/v1/responses", partial, "zero_text", "", false, false},
		{"tool after text", PlatformOpenAI, "/v1/responses", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\ndata: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"function_call\"}}\n\n", "always_free", "0", false, false},
		{"explicit free", PlatformOpenAI, "/v1/chat/completions", success, "always_free", "0.02", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Default.RateMultiplier = 1
			settings := NewSettingService(&panelRateLimitSettingRepo{}, cfg)
			rule := FinalDebitHeaderRule{Site: site, RequestIDHeader: "X-Provider-Request-Id", DebitHeader: "X-Final-Debit"}
			policy := &PerRequestZeroUsagePolicy{Mode: tc.mode, FinalReceiptSites: []string{}, FinalDebitHeaders: []FinalDebitHeaderRule{rule}}
			require.NoError(t, settings.UpdateSettings(t.Context(), &SystemSettings{PerRequestZeroUsagePolicy: policy}))
			price := 0.12
			group := &Group{ID: 21, Platform: tc.platform, RateMultiplier: 1, Status: StatusActive, Hydrated: true,
				ModelPricing: []ChannelModelPricing{{Platform: tc.platform, Models: []string{model}, BillingMode: BillingModePerRequest, PerRequestPrice: &price}}}
			key := &APIKey{ID: 37, GroupID: &group.ID, Group: group, User: &User{ID: 6}}
			account := &Account{ID: 123, Platform: tc.platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": site + "/v1", "api_key": "secret"}}
			ctx := WithPerRequestObservation(t.Context(), settings)
			target := site + tc.path
			if tc.name == "untrusted origin" {
				target = "https://provider.example.evil" + tc.path
			}
			req, err := http.NewRequestWithContext(ctx, "POST", target, nil)
			require.NoError(t, err)
			if tc.name == "outbound echo" {
				req.Header.Set(rule.DebitHeader, "0")
			}
			if tc.name == "recovered retry" {
				ObservePerRequestUpstream(req, account.ID)(nil)
			}
			resp := &http.Response{StatusCode: 200, Request: req, Body: io.NopCloser(strings.NewReader(tc.body)), Header: http.Header{}, Trailer: http.Header{}}
			resp.Header.Set(rule.RequestIDHeader, "provider-order-001")
			stream := strings.HasPrefix(tc.body, "data:") || strings.HasPrefix(tc.body, "event:")
			if stream {
				resp.Header.Set("Content-Type", "text/event-stream")
			}
			if tc.amount != "" {
				if stream && tc.name != "premature header" {
					resp.Trailer.Set(rule.DebitHeader, tc.amount)
				} else {
					resp.Header.Set(rule.DebitHeader, tc.amount)
				}
			}
			ObservePerRequestUpstream(req, account.ID)(resp)
			read, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, tc.body, string(read))
			require.NoError(t, resp.Body.Close())
			task := CopyPerRequestObservation(ctx, context.Background())
			logs := &openAIRecordUsageLogRepoStub{inserted: true}
			billing := &openAIRecordUsageBillingRepoStub{}
			rates := NewBillingService(cfg, nil)
			resolver := NewModelPricingResolver(nil, rates)
			if tc.platform == PlatformOpenAI {
				svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(logs, billing, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
				svc.settingService = settings
				svc.resolver = resolver
				result := &OpenAIForwardResult{RequestID: "req-01", Model: model, Stream: stream, ClientDisconnect: tc.name == "client cancel"}
				require.NoError(t, svc.RecordUsage(task, &OpenAIRecordUsageInput{APIKey: key, User: key.User, Account: account, Result: result, InboundEndpoint: tc.path, UpstreamEndpoint: tc.path}))
			} else {
				svc := &GatewayService{cfg: cfg, billingService: rates, resolver: resolver, settingService: settings, usageLogRepo: logs, usageBillingRepo: billing, billingCacheService: &BillingCacheService{}, deferredService: &DeferredService{}}
				result := &ForwardResult{RequestID: "req-02", Model: model, Stream: stream}
				if tc.name == "cache protected" {
					result.Usage.CacheReadInputTokens = 100
				}
				require.NoError(t, svc.RecordUsage(task, &RecordUsageInput{APIKey: key, User: key.User, Account: account, Result: result, InboundEndpoint: tc.path, UpstreamEndpoint: tc.path}))
			}
			require.Equal(t, 1, billing.calls)
			require.Equal(t, 1, logs.calls)
			row := logs.lastLog
			require.Equal(t, "per_request", *row.BillingMode)
			require.Equal(t, tc.waive, row.ActualCost == 0)
			require.Equal(t, row.ActualCost, billing.lastCmd.BalanceCost)
			require.Equal(t, row.ActualCost, *billing.lastCmd.QuotedActualCost)
			require.Equal(t, tc.freeSupplier, row.TotalCost == 0)
			if tc.name == "cache protected" || tc.name == "tool after text" {
				require.Nil(t, row.ProcurementCostSnapshot.PerRequestZeroUsage)
				return
			}
			audit := row.ProcurementCostSnapshot.PerRequestZeroUsage
			require.NotNil(t, audit)
			require.Equal(t, tc.waive, audit.Waived)
			require.Equal(t, tc.freeSupplier, audit.verified())
			if tc.freeSupplier {
				require.Zero(t, *row.AccountStatsCost)
				require.True(t, row.SLAExcluded)
			}
		})
	}
}
