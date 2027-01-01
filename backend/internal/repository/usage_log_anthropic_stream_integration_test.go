//go:build integration

package repository

import (
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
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
	settled := final
	settled.Usage.OutputTokens = 128000
	for id, audit := range map[string]*service.AnthropicStreamAudit{
		"historical":   nil,
		"normal":       nil,
		"legacy":       {Status: "recovered", NeedsReview: true, DisconnectReason: "client_context", BeforeDisconnect: &initial, Observed: final},
		"settled":      {Status: "recovered", DisconnectReason: "client_context", BeforeDisconnect: &initial, Observed: settled},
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
		if id == "settled" {
			log.OutputTokens = 128000
		}
		_, err := repo.Create(ctx, log)
		require.NoError(t, err)
	}
	for status, count := range map[string]int64{"": 8, "any_disconnect": 4, "needs_review": 4, "timeout": 1, "recovered": 2} {
		t.Run(status, func(t *testing.T) {
			filters := UsageLogFilters{UserID: user.ID, Platform: service.PlatformAnthropic, AnthropicStreamStatus: status, StartTime: &start, EndTime: &end}
			rows, page, err := repo.ListWithFilters(ctx, pagination.PaginationParams{Page: 1, PageSize: 10}, filters)
			require.NoError(t, err)
			require.Equal(t, count, page.Total)
			require.Len(t, rows, int(count))
			if status == "recovered" {
				for _, row := range rows {
					require.NotNil(t, row.ProcurementCostSnapshot)
					audit := row.ProcurementCostSnapshot.AnthropicStream
					require.NotNil(t, audit)
					require.Equal(t, &initial, audit.BeforeDisconnect)
					if row.RequestID == "stream-query-legacy" {
						require.True(t, audit.NeedsReview)
						require.Equal(t, 1, row.OutputTokens)
						require.Equal(t, final, audit.Observed)
					} else {
						require.Equal(t, "stream-query-settled", row.RequestID)
						require.False(t, audit.NeedsReview)
						require.Equal(t, 128000, row.OutputTokens)
						require.Equal(t, settled, audit.Observed)
					}
				}
			}
			stats, err := repo.GetStatsWithFilters(ctx, filters)
			require.NoError(t, err)
			require.Equal(t, count, stats.TotalRequests)
			if status == "recovered" {
				require.Equal(t, int64(128001), stats.TotalOutputTokens, "sum the original bills without repricing historical snapshots")
			}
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

func TestUsageLogAnthropicStreamRecoverySettlesOnce(t *testing.T) {
	ctx := t.Context()
	repo, cmd, usage, _ := durableBillingFixture(t)
	const output = 128000
	const price = output * 15e-6
	const charge = price * 1.1
	cmd.OutputTokens, cmd.BalanceCost, cmd.APIKeyQuotaCost = output, charge, charge
	usage.Stream, usage.Platform = true, service.PlatformAnthropic
	usage.InputTokens, usage.OutputTokens = 0, output
	usage.OutputCost, usage.TotalCost, usage.RateMultiplier, usage.ActualCost = price, price, 1.1, charge
	before := service.AnthropicStreamSnapshot{Any: true, InputKnown: true, OutputKnown: true, Usage: service.ClaudeUsage{OutputTokens: 1}}
	final := before
	final.Final, final.DeltaOutput, final.Usage.OutputTokens = true, true, output
	usage.ProcurementCostSnapshot = &service.ProcurementCostSnapshot{Version: 2, Basis: "account_usage", AnthropicStream: &service.AnthropicStreamAudit{
		Status: "recovered", DisconnectReason: "client_context", EndReason: "final_usage", BeforeDisconnect: &before, Observed: final,
	}}
	first, err := repo.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.True(t, first.Settled && first.Result.Applied)
	replay, err := repo.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.True(t, replay.Settled)
	require.False(t, replay.Result.Applied)
	require.Equal(t, output, replay.Event.Usage.OutputTokens)
	require.Equal(t, charge, replay.Event.Usage.ActualCost)
	require.Equal(t, usage.ProcurementCostSnapshot, replay.Event.Usage.ProcurementCostSnapshot)

	var balance, quota float64
	var logs int
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1", cmd.UserID).Scan(&balance))
	FlushBillingKeyQuota(t, repo.db)
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT quota_used FROM api_keys WHERE id=$1", cmd.APIKeyID).Scan(&quota))
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT count(*) FROM usage_logs WHERE request_id=$1 AND api_key_id=$2", cmd.RequestID, cmd.APIKeyID).Scan(&logs))
	require.Equal(t, 100-charge, balance)
	require.Equal(t, charge, quota)
	require.Equal(t, 1, logs)
}

func TestClaudeDrainGuardsTeamDepositUntilSettlement(t *testing.T) {
	ctx := t.Context()
	bill, cmd, usage, _ := durableBillingFixture(t)
	team := enableDepositTeam(t, bill.db, cmd.UserID)
	r := &teamRepository{db: bill.db}
	cmd.FundingLeaseID = uuid.NewString()
	id := cmd.FundingLeaseID
	started, err := r.BeginPersonalTransferLease(ctx, cmd.UserID, id, service.PersonalLeaseOrigin{})
	require.NoError(t, err)
	require.True(t, started)
	preview := func() *service.TeamDepositPreview {
		p, err := r.PreviewTeamDeposit(ctx, team, cmd.UserID)
		require.NoError(t, err)
		return p
	}
	require.Equal(t, 99.0, preview().Available)
	require.ErrorIs(t, r.ProtectClaudeDrain(ctx, cmd.UserID+1, id), service.ErrBillingServiceUnavailable)
	require.NoError(t, r.ProtectClaudeDrain(ctx, cmd.UserID, id))
	require.NoError(t, r.ProtectClaudeDrain(ctx, cmd.UserID, id))
	ref := uuid.NewString()
	deposit := func(amount string) (*service.TeamWalletTransferResult, error) {
		return r.DepositToTeamAtomic(ctx, team, cmd.UserID, decimal.RequireFromString(amount), ref, "")
	}
	blocked := func() {
		p := preview()
		require.True(t, p.ClaudeDrainPending)
		require.Zero(t, p.Available)
		_, err := deposit("99")
		require.ErrorIs(t, err, service.ErrTeamUnsettledPersonalBilling)
	}
	blocked()
	require.NoError(t, r.EstimatePersonalTransfer(ctx, cmd.UserID, id, decimal.NewFromInt(1)))
	blocked()
	require.NoError(t, r.MarkPersonalTransferUncertain(ctx, id))
	blocked()
	const cost = 2.112
	cmd.OutputTokens, cmd.BalanceCost, cmd.APIKeyQuotaCost = 128000, cost, cost
	usage.Platform, usage.Stream = service.PlatformAnthropic, true
	usage.InputTokens, usage.OutputTokens = 0, 128000
	usage.OutputCost, usage.TotalCost, usage.RateMultiplier, usage.ActualCost = 1.92, 1.92, 1.1, cost
	before := service.AnthropicStreamSnapshot{Any: true, OutputKnown: true, Usage: service.ClaudeUsage{OutputTokens: 1}}
	final := before
	final.Final, final.DeltaOutput, final.Usage.OutputTokens = true, true, 128000
	usage.ProcurementCostSnapshot = &service.ProcurementCostSnapshot{Version: 2, Basis: "account_usage", AnthropicStream: &service.AnthropicStreamAudit{
		Status: "recovered", DisconnectReason: "client_context", EndReason: "final_usage", BeforeDisconnect: &before, Observed: final,
	}}
	for i := range 2 {
		res, err := bill.ApplyUsage(ctx, &cmd, &usage)
		require.NoError(t, err)
		require.Equal(t, i == 0, res.Result.Applied)
		require.Equal(t, 128000, res.Event.Usage.OutputTokens)
	}
	p := preview()
	require.False(t, p.ClaudeDrainPending)
	require.Zero(t, p.Active)
	require.Equal(t, 97.888, p.Balance)
	require.Equal(t, 97.888, p.Available)
	_, err = deposit("99")
	require.ErrorIs(t, err, service.ErrTeamUserInsufficientFunds)
	for i := range 2 {
		res, err := deposit("97.888")
		require.NoError(t, err)
		require.Equal(t, i == 1, res.IdempotentReplay)
	}
	require.Zero(t, preview().Balance)
	var wallet, quota float64
	var rows int
	FlushBillingKeyQuota(t, bill.db)
	require.NoError(t, bill.db.QueryRowContext(ctx, `SELECT (SELECT balance FROM teams WHERE id=$1), (SELECT quota_used FROM api_keys WHERE id=$2), (SELECT count(*) FROM usage_logs WHERE api_key_id=$2 AND request_id=$3)`, team, cmd.APIKeyID, cmd.RequestID).Scan(&wallet, &quota, &rows))
	require.Equal(t, 97.888, wallet)
	require.Equal(t, cost, quota)
	require.Equal(t, 1, rows)
}

func TestClaudeDrainDepositScope(t *testing.T) {
	ctx := t.Context()
	db, team, user, _ := teamBillingFixture(t)
	r := &teamRepository{db: db}
	begin := func() string {
		id := uuid.NewString()
		ok, err := r.BeginPersonalTransferLease(ctx, user, id, service.PersonalLeaseOrigin{})
		require.NoError(t, err)
		require.True(t, ok)
		return id
	}
	ordinary, drain, sub := begin(), begin(), begin()
	require.NoError(t, r.ReservePersonalTransfer(ctx, user, sub, decimal.Zero))
	require.NoError(t, r.ProtectClaudeDrain(ctx, user, sub))
	require.NoError(t, r.ProtectClaudeDrain(ctx, user, drain))
	p, err := r.PreviewTeamDeposit(ctx, team, user)
	require.NoError(t, err)
	require.True(t, p.ClaudeDrainPending)
	require.NoError(t, r.EndPersonalTransferLease(ctx, drain))
	p, err = r.PreviewTeamDeposit(ctx, team, user)
	require.NoError(t, err)
	require.False(t, p.ClaudeDrainPending)
	require.Equal(t, 99.0, p.Available)
	require.NoError(t, r.EndPersonalTransferLease(ctx, ordinary))
	require.NoError(t, r.EndPersonalTransferLease(ctx, sub))
}
