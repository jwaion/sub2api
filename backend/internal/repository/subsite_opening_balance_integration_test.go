//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestOpeningQueuedDebit(t *testing.T) {
	for _, tc := range []struct {
		name, fee            string
		merge, lease, reject bool
		after                float64
	}{
		{"queued_99", "99", true, false, true, 97.888},
		{"queued_cent_above", "97.89", true, false, true, 97.888},
		{"queued_cent_below", "97.88", true, false, false, 0.008},
		{"queued_free", "0", true, false, false, 97.888},
		{"direct", "99", false, false, true, 97.888},
		{"personal_lease", "99", true, true, true, 97.888},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			bill, cmd, usage, client := durableBillingFixture(t)
			settings := NewSettingRepository(client)
			require.NoError(t, settings.Set(ctx, "subsites_enabled", "true"))
			require.NoError(t, settings.Set(ctx, service.SettingKeySubsiteOpeningFee, tc.fee))
			sites := service.NewSubsiteService(NewSubsiteRepository(bill.db), service.NewSettingService(settings, nil))
			if tc.merge {
				bill.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
			}
			if tc.lease {
				enableDepositTeam(t, bill.db, cmd.UserID)
				r := &teamRepository{db: bill.db}
				cmd.FundingLeaseID = uuid.NewString()
				ok, err := r.BeginPersonalTransferLease(ctx, cmd.UserID, cmd.FundingLeaseID, service.PersonalLeaseOrigin{APIKeyID: cmd.APIKeyID, Turn: 1})
				require.NoError(t, err)
				require.True(t, ok)
				require.NoError(t, r.ProtectClaudeDrain(ctx, cmd.UserID, cmd.FundingLeaseID))
			}
			cost := 2.112
			cmd.OutputTokens, cmd.BalanceCost, cmd.APIKeyQuotaCost, cmd.QuotedActualCost = 128000, cost, cost, &cost
			cmd.BillingType = service.BillingTypeBalance
			usage.Platform, usage.Stream = service.PlatformAnthropic, true
			usage.InputTokens, usage.OutputTokens = 0, 128000
			usage.OutputCost, usage.TotalCost, usage.RateMultiplier, usage.ActualCost = 1.92, 1.92, 1.1, cost
			before := service.AnthropicStreamSnapshot{Any: true, OutputKnown: true, Usage: service.ClaudeUsage{OutputTokens: 1}}
			final := before
			final.Final, final.DeltaOutput, final.Usage.OutputTokens = true, true, 128000
			usage.ProcurementCostSnapshot = &service.ProcurementCostSnapshot{Version: 2, Basis: "account_usage", AnthropicStream: &service.AnthropicStreamAudit{Status: "recovered", DisconnectReason: "client_context", EndReason: "final_usage", BeforeDisconnect: &before, Observed: final}}
			queued := tc.merge && !tc.lease
			for i := range 2 {
				res, err := bill.ApplyUsage(ctx, &cmd, &usage)
				require.NoError(t, err)
				require.Equal(t, i == 0, res.Result.Applied)
				require.Equal(t, 128000, res.Event.Usage.OutputTokens)
				if i == 0 {
					require.Equal(t, queued, res.Result.BalanceQueued)
				}
			}
			effective, err := bill.EffectiveBillingBalance(ctx, cmd.UserID)
			require.NoError(t, err)
			require.Equal(t, 97.888, effective)
			snapshot := func(stage string) (float64, int, float64) {
				var balance, quota, pending float64
				var sites, logs int
				FlushBillingKeyQuota(t, bill.db)
				require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT balance,(SELECT COALESCE(sum(amount_usd),0) FROM billing_balance_pending WHERE user_id=$1),(SELECT count(*) FROM subsites WHERE owner_user_id=$1),(SELECT count(*) FROM usage_logs WHERE api_key_id=$2 AND request_id=$3),(SELECT quota_used FROM api_keys WHERE id=$2) FROM users WHERE id=$1", cmd.UserID, cmd.APIKeyID, cmd.RequestID).Scan(&balance, &pending, &sites, &logs, &quota))
				require.Equal(t, 1, logs)
				require.Equal(t, cost, quota)
				t.Logf("%s fee=%s queued=%t balance=%.8f pending=%.8f sites=%d usage=%d quota=%.8f", stage, tc.fee, queued, balance, pending, sites, logs, quota)
				return balance, sites, pending
			}
			_, _, pending := snapshot("after usage and replay")
			if queued {
				require.Equal(t, cost, pending)
			} else {
				require.Zero(t, pending)
			}
			in := service.SubsiteOpeningInput{SiteName: "Example", DomainMode: "none"}
			_, openErr := sites.OpenSite(ctx, cmd.UserID, in)
			snapshot("after opening")
			if openErr == nil {
				_, repeatErr := sites.OpenSite(ctx, cmd.UserID, in)
				require.Error(t, repeatErr)
			}
			for i := range 2 {
				batch, err := bill.FlushBalanceSettlements(ctx)
				require.NoError(t, err)
				if queued && i == 0 {
					require.Equal(t, 1, batch.Selected)
				} else {
					require.Zero(t, batch.Selected)
				}
			}
			again, err := bill.ApplyUsage(ctx, &cmd, &usage)
			require.NoError(t, err)
			require.False(t, again.Result.Applied)
			after, count, pending := snapshot("after flush and replay")
			require.Zero(t, pending)
			require.Equal(t, tc.after, after)
			if tc.reject {
				require.ErrorIs(t, openErr, service.ErrSubsiteInsufficientBalance)
				require.Zero(t, count)
			} else {
				require.NoError(t, openErr)
				require.Equal(t, 1, count)
			}
		})
	}
}

func TestOpeningQueuedDebitWaitsForCommit(t *testing.T) {
	bill, cmd, usage, _ := durableBillingFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	bill.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
	cost := 2.112
	cmd.BalanceCost, cmd.APIKeyQuotaCost, cmd.QuotedActualCost, usage.ActualCost = cost, cost, &cost, cost
	uid := cmd.UserID

	// Hold the last write of a real queued debit after its KEY SHARE lock.
	barrier, err := bill.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = barrier.Rollback() }()
	var pid int
	require.NoError(t, barrier.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid))
	_, err = barrier.ExecContext(ctx, "LOCK TABLE billing_balance_pending IN SHARE MODE")
	require.NoError(t, err)
	waiter := func(blocker int) int {
		t.Helper()
		var waiting int
		require.Eventually(t, func() bool {
			var current int
			err := bill.db.QueryRowContext(ctx, "SELECT pid FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)) LIMIT 1", blocker).Scan(&current)
			if err != nil {
				return false
			}
			waiting = current
			return true
		}, 5*time.Second, 10*time.Millisecond)
		return waiting
	}
	type outcome struct {
		usage *service.UsageBillingRecovery
		err   error
	}
	done := make(chan outcome, 1)
	go func() { res, err := bill.ApplyUsage(ctx, &cmd, &usage); done <- outcome{res, err} }()
	writer := waiter(pid)
	opening := make(chan error, 1)
	go func() {
		_, err := (&subsiteRepository{db: bill.db}).CreateOpening(ctx, uid, service.SubsiteOpeningParams{SiteName: "Example", Fee: 99})
		opening <- err
	}()
	applicant := waiter(writer)
	t.Logf("observed lock chain barrier=%d writer=%d applicant=%d", pid, writer, applicant)
	require.NoError(t, barrier.Commit())
	debit := <-done
	require.NoError(t, debit.err)
	require.True(t, debit.usage.Result.Applied && debit.usage.Result.BalanceQueued)
	openErr := <-opening
	batch, err := bill.FlushBalanceSettlements(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, batch.Selected)
	var balance float64
	var sites int
	require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT balance,(SELECT count(*) FROM subsites WHERE owner_user_id=$1) FROM users WHERE id=$1", uid).Scan(&balance, &sites))
	t.Logf("after competing transactions balance=%.8f sites=%d opening=%v", balance, sites, openErr)
	require.ErrorIs(t, openErr, service.ErrSubsiteInsufficientBalance)
	require.Zero(t, sites)
	require.Equal(t, 97.888, balance)
}
