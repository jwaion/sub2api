//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

// Exercise RecordUsage and durable delivery with the existing in-memory journal.
// It rejects conflicting fingerprints and counts monetary applications separately
// from attempts. PostgreSQL's transaction boundary is tested in repository.
func TestAnthropicDisconnectBillingDurable(t *testing.T) {
	for _, rate := range []float64{0.9, 1.1, 1.3} {
		for _, subscription := range []bool{false, true} {
			t.Run(fmt.Sprintf("rate=%.1f/subscription=%t", rate, subscription), func(t *testing.T) {
				repo := &ultrafastUsageRepo{
					events:  make(map[UsageBillingEventKey]UsageBillingEvent),
					applied: make(map[UsageBillingEventKey]bool),
					pending: make(map[UsageBillingEventKey]bool),
				}
				cache := &ultrafastUsageCache{}
				svc := newGatewayRecordUsageServiceWithBillingRepoForTest(nil, repo, nil, nil)
				svc.billingCacheService = &BillingCacheService{cache: cache, cfg: svc.cfg}
				svc.billingService = newTestBillingServiceWithPrices(map[string]*ModelPricing{
					"claude-sonnet-4": {
						InputPricePerToken: 3e-6, OutputPricePerToken: 15e-6,
						CacheReadPricePerToken: 0.3e-6, CacheCreationPricePerToken: 3.75e-6,
						CacheCreation5mPrice: 3.75e-6, CacheCreation1hPrice: 6e-6, SupportsCacheBreakdown: true,
					},
				})
				svc.resolver = NewModelPricingResolver(nil, svc.billingService)
				group := &Group{ID: 12, RateMultiplier: 1.3, Platform: PlatformAnthropic}
				if rate != group.RateMultiplier {
					svc.userGroupRateResolver = newUserGroupRateResolver(&userGroupRateResolverRepoStub{rate: &rate}, nil, time.Minute, nil, "")
				}
				accountRate := 0.8
				input := &RecordUsageInput{
					APIKey:        &APIKey{ID: 13, GroupID: &group.ID, Group: group, Quota: 100, RateLimit5h: 100},
					APIKeyService: &ultrafastUsageKeyUpdater{},
					User:          &User{ID: 14},
					Account: &Account{ID: 15, Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
						RateMultiplier: &accountRate, Extra: map[string]any{"quota_limit": 100.0}},
					RequestPayloadHash: HashUsageRequestPayload([]byte("same-request")),
				}
				if subscription {
					group.SubscriptionType = SubscriptionTypeSubscription
					input.Subscription = &UserSubscription{ID: 16}
				}

				ctx, cancel := context.WithCancel(context.WithValue(t.Context(), ctxkey.ClientRequestID, "disconnect-test"))
				cancel()
				var meter anthropicStreamMeter
				meter.observe("message_start", `{"type":"message_start","message":{"usage":{"input_tokens":2,"output_tokens":1,"cache_read_input_tokens":85240,"cache_creation_input_tokens":50,"cache_creation":{"ephemeral_5m_input_tokens":20,"ephemeral_1h_input_tokens":30}}}}`)
				before := meter.snapshot()
				meter.observe("message_delta", `{"type":"message_delta","usage":{"output_tokens":100}}`)
				meter.observe("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":16493}}`)
				after := meter.snapshot()
				require.True(t, after.Final)
				for range 2 {
					input.Result = &ForwardResult{
						RequestID: "vendor-trace", UpstreamHeaders: http.Header{ProviderUsageIDHeader: {"provider-usage-id"}},
						Model: "claude-sonnet-4", Stream: true, ClientDisconnect: true, Usage: before.Usage,
						AnthropicStream: &AnthropicStreamAudit{
							Status: "recovered", NeedsReview: true, BeforeDisconnect: &before, Observed: after,
						},
					}
					require.NoError(t, svc.RecordUsage(ctx, input))
				}

				require.Len(t, repo.commands, 2)
				require.NotEmpty(t, repo.commands[0].RequestFingerprint)
				require.Equal(t, repo.commands[0].RequestFingerprint, repo.commands[1].RequestFingerprint)
				require.Equal(t, 1, repo.applications)
				require.Equal(t, 1, repo.acknowledgements)
				event := ultrafastUsageEvent(t, repo)
				cmd, usage := event.Command, event.Usage
				require.Equal(t, "client:disconnect-test", cmd.RequestID)
				require.NotNil(t, usage.UpstreamRequestID)
				require.Equal(t, "provider-usage-id", *usage.UpstreamRequestID)
				require.Equal(t, 1, cmd.OutputTokens)
				require.Equal(t, 1, usage.OutputTokens)
				require.Equal(t, 20, usage.CacheCreation5mTokens)
				require.Equal(t, 30, usage.CacheCreation1hTokens)
				require.Equal(t, rate, usage.RateMultiplier)
				require.Equal(t, &accountRate, usage.AccountRateMultiplier)
				const read = 85240 * 0.3e-6
				const create = 20*3.75e-6 + 30*6e-6
				const base = 2*3e-6 + 15e-6 + read + create
				charge := QuantizeUsageBillingAmount(base * rate)
				require.InDelta(t, read, usage.CacheReadCost, 1e-12)
				require.InDelta(t, create, usage.CacheCreationCost, 1e-12)
				require.InDelta(t, base, usage.TotalCost, 1e-12)
				require.Equal(t, charge, usage.ActualCost)
				require.Equal(t, charge, cmd.APIKeyQuotaCost)
				require.Equal(t, charge, cmd.APIKeyRateLimitCost)
				require.Equal(t, QuantizeUsageBillingAmount(base*accountRate), cmd.AccountQuotaCost)
				if subscription {
					require.Zero(t, cmd.BalanceCost)
					require.Equal(t, charge, cmd.SubscriptionCost)
					require.Equal(t, 1, cache.subscription)
				} else {
					require.Zero(t, cmd.SubscriptionCost)
					require.Equal(t, charge, cmd.BalanceCost)
					require.Equal(t, charge, cmd.PlatformQuotaCost)
					require.Equal(t, 1, cache.balance)
				}

				// Validate round-trip through the same JSON used for persisted evidence.
				raw, err := json.Marshal(usage.ProcurementCostSnapshot)
				require.NoError(t, err)
				require.Contains(t, string(raw), `"anthropic_stream"`)
				var restored ProcurementCostSnapshot
				require.NoError(t, json.Unmarshal(raw, &restored))
				audit := restored.AnthropicStream
				require.NotNil(t, audit)
				require.NotNil(t, audit.BeforeDisconnect)
				require.Equal(t, 1, audit.BeforeDisconnect.Usage.OutputTokens)
				require.Equal(t, 16493, audit.Observed.Usage.OutputTokens)
				require.True(t, audit.Observed.Final)
				require.True(t, audit.NeedsReview)

				// A replay cannot turn recovered evidence into a larger charge.
				input.Result.Usage = after.Usage
				require.ErrorIs(t, svc.RecordUsage(ctx, input), ErrUsageBillingRequestConflict)
				require.Equal(t, 1, repo.applications)
			})
		}
	}
}

func TestAnthropicDisconnectBillingUnknownAndExplicitZero(t *testing.T) {
	logs := &openAIRecordUsageLogRepoStub{}
	billing := &openAIRecordUsageBillingRepoStub{}
	svc := newGatewayRecordUsageServiceWithBillingRepoForTest(logs, billing, nil, nil)
	hold := &InflightReservation{}
	ctx := WithInflightReservation(t.Context(), hold)
	input := &RecordUsageInput{
		Result: &ForwardResult{
			RequestID: "unknown", ClientDisconnect: true, Stream: true, Model: "claude-sonnet-4",
			UsageUnavailable: true, AnthropicStream: &AnthropicStreamAudit{Status: "partial", NeedsReview: true},
		},
		User: &User{ID: 71}, APIKey: &APIKey{ID: 72},
		Account: &Account{ID: 73, Platform: PlatformAnthropic, Type: AccountTypeAPIKey},
	}
	require.Error(t, svc.RecordUsage(ctx, input))
	require.True(t, hold.holdUntilExpiry.Load())
	require.Zero(t, billing.calls)
	require.Zero(t, logs.calls)

	var meter anthropicStreamMeter
	meter.observe("message_start", `{"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":1}}}`)
	meter.observe("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`)
	final := meter.snapshot()
	require.True(t, final.Final)
	require.True(t, final.OutputKnown)
	input.Result = &ForwardResult{RequestID: "explicit-zero", Model: "claude-sonnet-4", Stream: true, Usage: final.Usage}
	require.NoError(t, svc.RecordUsage(t.Context(), input))
	require.Equal(t, 1, billing.calls)
	require.Zero(t, billing.lastCmd.BalanceCost)
	require.Equal(t, 1, logs.calls)
	require.Zero(t, logs.lastLog.OutputTokens)
	require.Zero(t, logs.lastLog.ActualCost)
}
