//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

// Exercise RecordUsage and durable delivery with the existing in-memory journal.
// It rejects conflicting fingerprints and counts monetary applications separately
// from attempts. PostgreSQL's transaction boundary is tested in repository.
func TestAnthropicDisconnectBillingDurable(t *testing.T) {
	// Drive a real disconnect through the forwarding path. A cumulative final
	// count replaces both the initial token and intermediate delta.
	var recovered *ForwardResult
	synctest.Test(t, func(t *testing.T) {
		st := startDrainTest(t, 610, 0, 0, "")
		st.send(t, drainStart)
		st.disconnect()
		synctest.Wait()
		st.send(t, "data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":100}}\n\n")
		time.Sleep(483 * time.Second)
		st.send(t, drainFinal)
		st.finish(t)
		resp := &http.Response{Header: http.Header{
			"X-Request-Id":        {"vendor-trace"},
			ProviderUsageIDHeader: {"provider-usage-id"},
		}}
		recovered = partialStreamUsageResult(nil, resp, st.r, "claude-sonnet-4", "claude-sonnet-4", time.Now(), st.err)
	})
	require.NotNil(t, recovered)
	require.False(t, recovered.UsageUnavailable)
	require.True(t, recovered.ClientDisconnect)
	require.Equal(t, 128000, recovered.Usage.OutputTokens)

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
				for range 2 {
					result := *recovered
					input.Result = &result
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
				require.Equal(t, 128000, cmd.OutputTokens)
				require.Equal(t, 128000, usage.OutputTokens)
				require.Equal(t, 30, usage.CacheCreation5mTokens)
				require.Equal(t, 20, usage.CacheCreation1hTokens)
				require.Equal(t, rate, usage.RateMultiplier)
				require.Equal(t, &accountRate, usage.AccountRateMultiplier)
				const read = 85240 * 0.3e-6
				const create = 30*3.75e-6 + 20*6e-6
				const output = 128000 * 15e-6
				const base = 2*3e-6 + output + read + create
				charge := QuantizeUsageBillingAmount(base * rate)
				require.InDelta(t, output, usage.OutputCost, 1e-12)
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
				require.Equal(t, "recovered", audit.Status)
				require.Equal(t, 128000, audit.Observed.Usage.OutputTokens)
				require.True(t, audit.Observed.Final)
				require.False(t, audit.NeedsReview)

				// Neither the original partial amount nor a delta can be billed again.
				input.Result.Usage = audit.BeforeDisconnect.Usage
				require.ErrorIs(t, svc.RecordUsage(ctx, input), ErrUsageBillingRequestConflict)
				input.Result.Usage.OutputTokens = 128000 - 1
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
