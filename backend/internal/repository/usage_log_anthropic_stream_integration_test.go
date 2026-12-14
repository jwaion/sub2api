//go:build integration

package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUsageLogAnthropicStreamSnapshotQueries(t *testing.T) {
	ctx := t.Context()
	tx := testEntTx(t)
	client := tx.Client()
	repo := newUsageLogRepositoryWithSQL(client, tx)
	user := mustCreateUser(t, client, &service.User{Email: "drain-test@example.invalid"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "drain-test-key", Name: "Fixture"})
	account := mustCreateAccount(t, client, &service.Account{Name: "Fixture", Platform: service.PlatformAnthropic})
	start := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	initial := service.AnthropicStreamSnapshot{Any: true, InputKnown: true, OutputKnown: true,
		Usage: service.ClaudeUsage{InputTokens: 2, OutputTokens: 1, CacheReadInputTokens: 85240}}
	final := initial
	final.Final, final.DeltaOutput, final.Usage.OutputTokens = true, true, 16493
	for id, audit := range map[string]*service.AnthropicStreamAudit{
		"historical":   nil,
		"normal":       nil,
		"recovered":    {Status: "recovered", NeedsReview: true, DisconnectReason: "client_context", BeforeDisconnect: &initial, Observed: final},
		"timeout":      {Status: "timeout", NeedsReview: true, DisconnectReason: "client_context", BeforeDisconnect: &initial, Observed: initial},
		"partial":      {Status: "partial", NeedsReview: true, Observed: initial},
		"disconnected": {Status: "disconnected", DisconnectReason: "flush_failed", BeforeDisconnect: &final, Observed: final},
		"interrupted":  {Status: "interrupted", NeedsReview: true, Observed: initial},
	} {
		log := &service.UsageLog{
			RequestID: "stream-query-" + id, UserID: user.ID, APIKeyID: key.ID, AccountID: account.ID,
			Platform: service.PlatformAnthropic, Model: "claude-fixture", Stream: true, OutputTokens: 1,
			CreatedAt: start.Add(time.Hour),
		}
		if id != "historical" {
			log.ProcurementCostSnapshot = &service.ProcurementCostSnapshot{Version: 2, Basis: "account_usage", AnthropicStream: audit}
		}
		if id == "normal" || id == "disconnected" {
			log.OutputTokens = 16493
		}
		_, err := repo.Create(ctx, log)
		require.NoError(t, err)
	}
	for status, count := range map[string]int64{"": 7, "any_disconnect": 3, "needs_review": 4, "timeout": 1, "recovered": 1} {
		t.Run(status, func(t *testing.T) {
			filters := UsageLogFilters{UserID: user.ID, Platform: service.PlatformAnthropic, AnthropicStreamStatus: status, StartTime: &start, EndTime: &end}
			rows, page, err := repo.ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 10}, filters)
			require.NoError(t, err)
			require.Equal(t, count, page.Total)
			require.Len(t, rows, int(count))
			if status == "recovered" {
				require.Equal(t, 1, rows[0].OutputTokens)
				require.NotNil(t, rows[0].ProcurementCostSnapshot)
				require.NotNil(t, rows[0].ProcurementCostSnapshot.AnthropicStream)
				require.Equal(t, final, rows[0].ProcurementCostSnapshot.AnthropicStream.Observed)
			}
			stats, err := repo.GetStatsWithFilters(ctx, filters)
			require.NoError(t, err)
			require.Equal(t, count, stats.TotalRequests)
			trend, err := repo.GetUsageTrendWithUsageFilters(ctx, start, end, "day", filters)
			require.NoError(t, err)
			require.Len(t, trend, 1)
			require.Equal(t, count, trend[0].Requests)
			models, err := repo.GetModelStatsWithUsageFiltersBySource(ctx, start, end, filters, usagestats.ModelSourceRequested)
			require.NoError(t, err)
			require.Len(t, models, 1)
			require.Equal(t, count, models[0].Requests)
			groups, err := repo.GetGroupStatsWithUsageFilters(ctx, start, end, filters)
			require.NoError(t, err)
			require.Len(t, groups, 1)
			require.Equal(t, count, groups[0].Requests)
		})
	}
}
