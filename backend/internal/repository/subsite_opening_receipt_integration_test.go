//go:build integration

package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Exercise the interval after a receipt decision commits but before the
// settlement worker consumes it. There is no personal transfer lease here.
func TestOpeningReceiptDebit(t *testing.T) {
	for _, tc := range []struct {
		name, fee                   string
		extraQueue, timeout, reject bool
		want                        float64
	}{
		{"charged", "99", false, false, true, 97.888},
		{"expired", "99", false, true, true, 97.888},
		{"affordable", "97.88", false, false, false, 0.008},
		{"free", "0", false, false, false, 97.888},
		{"both_pending", "97", true, false, true, 95.776},
		{"both_affordable", "95.77", true, false, false, 0.006},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			bill, cmd, usage, client := durableBillingFixture(t)
			settings := NewSettingRepository(client)
			require.NoError(t, settings.Set(ctx, "subsites_enabled", "true"))
			require.NoError(t, settings.Set(ctx, service.SettingKeySubsiteOpeningFee, tc.fee))
			sites := service.NewSubsiteService(NewSubsiteRepository(bill.db), service.NewSettingService(settings, nil))
			cost := 2.112
			cmd.BalanceCost, cmd.APIKeyQuotaCost, cmd.QuotedActualCost = cost, cost, &cost
			usage.ActualCost, usage.TotalCost = cost, cost
			count := 1
			if tc.extraQueue {
				bill.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
				q, u := cmd, usage
				q.RequestID = uuid.NewString()
				u.RequestID = q.RequestID
				res, err := bill.ApplyUsage(ctx, &q, &u)
				require.NoError(t, err)
				require.True(t, res.Result.BalanceQueued)
				count++
			}
			stamp := time.Now().Add(-4 * time.Minute).Unix()
			mode := "per_request"
			cmd.ReviewAccountFingerprint = "snapshot"
			usage.BillingMode, usage.Stream, usage.InputTokens, usage.CreatedAt = &mode, true, 0, time.Unix(stamp, 0)
			const order = "2026010203040512345678901234567AbCdEfG1"
			usage.ProcurementCostSnapshot = &service.ProcurementCostSnapshot{Version: 2, PerRequestZeroUsage: &service.PerRequestZeroUsageAudit{
				Mode: "review_failed", Decision: "review_pending", Failure: "upstream_error", RequestID: order, Source: "new_api", StartedAt: stamp - 10, EndedAt: stamp,
				Attempts: []service.NewAPIRequestAttempt{{RequestID: order, StartedAt: stamp - 10, Status: 200}},
			}}
			for range 2 {
				require.NoError(t, bill.StageUsageBilling(ctx, &cmd, &usage))
			}
			key := service.UsageBillingEventKey{RequestID: cmd.RequestID, APIKeyID: cmd.APIKeyID}
			if tc.timeout {
				_, err := bill.db.ExecContext(ctx, "UPDATE usage_billing_events SET next_attempt_at=NOW()-INTERVAL '1 second' WHERE request_id=$1 AND api_key_id=$2", key.RequestID, key.APIKeyID)
				require.NoError(t, err)
			} else {
				_, err := bill.db.ExecContext(ctx, "UPDATE usage_billing_events SET staged_at=NOW()-INTERVAL '90 seconds' WHERE request_id=$1 AND api_key_id=$2", key.RequestID, key.APIKeyID)
				require.NoError(t, err)
				jobs, err := bill.ClaimNewAPIReviews(ctx)
				require.NoError(t, err)
				require.Len(t, jobs, 1)
				require.Equal(t, key, jobs[0].Key)
				jobs[0].Review.State = "charged"
				require.NoError(t, bill.SaveNewAPIReviews(ctx, jobs))
			}
			var due int
			require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT count(*) FROM usage_billing_events WHERE request_id=$1 AND api_key_id=$2 AND state='pending' AND next_attempt_at<=NOW()", key.RequestID, key.APIKeyID).Scan(&due))
			require.Equal(t, 1, due)
			in := service.SubsiteOpeningInput{SiteName: "Example", DomainMode: "none"}
			_, openErr := sites.OpenSite(ctx, cmd.UserID, in)
			restart := &usageBillingRepository{db: bill.db}
			for range 2 {
				res, err := restart.ApplyStagedUsageBilling(ctx, key)
				require.NoError(t, err)
				require.True(t, res.Settled)
				require.Equal(t, cost, res.Event.Command.BalanceCost)
				_, err = restart.FlushBalanceSettlements(ctx)
				require.NoError(t, err)
			}
			var balance, quota float64
			var sitesCount, logs int
			FlushBillingKeyQuota(t, bill.db)
			require.NoError(t, bill.db.QueryRowContext(ctx, `SELECT balance,(SELECT count(*) FROM subsites WHERE owner_user_id=$1),
                (SELECT count(*) FROM usage_logs WHERE api_key_id=$2),(SELECT quota_used FROM api_keys WHERE id=$2) FROM users WHERE id=$1`, cmd.UserID, cmd.APIKeyID).Scan(&balance, &sitesCount, &logs, &quota))
			t.Logf("fee=%s balance=%.8f sites=%d usage=%d quota=%.8f opening=%v", tc.fee, balance, sitesCount, logs, quota, openErr)
			require.Equal(t, count, logs)
			require.Equal(t, cost*float64(count), quota)
			require.Equal(t, tc.want, balance)
			if tc.reject {
				require.ErrorIs(t, openErr, service.ErrSubsiteInsufficientBalance)
				require.Zero(t, sitesCount)
				require.NoError(t, settings.Set(ctx, service.SettingKeySubsiteOpeningFee, "95.77"))
				_, err := sites.OpenSite(ctx, cmd.UserID, in)
				require.NoError(t, err)
			} else {
				require.NoError(t, openErr)
				require.Equal(t, 1, sitesCount)
			}
			_, err := sites.OpenSite(ctx, cmd.UserID, in)
			require.Error(t, err)
		})
	}
}

// The receipt only affects its owner. Once the settlement worker applies
// a verified waiver, the original quote must no longer reduce affordability.
func TestOpeningReceiptDebitWaiver(t *testing.T) {
	testOpeningReceiptDebitWaiver(t, false)
}

func TestSubsiteClaudeDrainReceiptWaiver(t *testing.T) {
	testOpeningReceiptDebitWaiver(t, true)
}

func testOpeningReceiptDebitWaiver(t *testing.T, drain bool) {
	ctx := t.Context()
	bill, cmd, usage, client := durableBillingFixture(t)
	other := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.invalid", PasswordHash: "hash", Balance: 100})
	stamp := time.Now().Add(-4 * time.Minute).Unix()
	mode := "per_request"
	cost := 2.112
	cmd.BalanceCost, cmd.APIKeyQuotaCost, cmd.QuotedActualCost = cost, cost, &cost
	cmd.ReviewAccountFingerprint = "snapshot"
	usage.ActualCost, usage.TotalCost = cost, cost
	usage.BillingMode, usage.Stream, usage.InputTokens, usage.CreatedAt = &mode, true, 0, time.Unix(stamp, 0)
	const order = "2026010203040512345678901234567AbCdEfG2"
	usage.ProcurementCostSnapshot = &service.ProcurementCostSnapshot{Version: 2, PerRequestZeroUsage: &service.PerRequestZeroUsageAudit{
		Mode: "review_failed", Decision: "review_pending", Failure: "upstream_error", RequestID: order, Source: "new_api", StartedAt: stamp - 10, EndedAt: stamp, TrustedReceipt: true,
		Attempts: []service.NewAPIRequestAttempt{{RequestID: order, StartedAt: stamp - 10, Status: 200}},
	}}
	if drain {
		cmd.FundingLeaseID = uuid.NewString()
		ok, err := (&teamRepository{db: bill.db}).BeginPersonalTransferLease(ctx, cmd.UserID, cmd.FundingLeaseID, service.PersonalLeaseOrigin{APIKeyID: cmd.APIKeyID, ClaudeDrainOnly: true})
		require.NoError(t, err)
		require.True(t, ok)
	}
	require.NoError(t, bill.StageUsageBilling(ctx, &cmd, &usage))
	r := &subsiteRepository{db: bill.db}
	p := service.SubsiteOpeningParams{SiteName: "Test", Fee: 100}
	_, err := r.CreateOpening(ctx, other.ID, p)
	require.NoError(t, err)
	_, err = r.CreateOpening(ctx, cmd.UserID, p)
	if drain {
		require.ErrorIs(t, err, service.ErrSubsiteClaudeDrainPending)
	} else {
		require.ErrorIs(t, err, service.ErrSubsiteInsufficientBalance)
	}
	_, err = bill.db.ExecContext(ctx, "UPDATE usage_billing_events SET staged_at=NOW()-INTERVAL '90 seconds' WHERE request_id=$1 AND api_key_id=$2", cmd.RequestID, cmd.APIKeyID)
	require.NoError(t, err)
	jobs, err := bill.ClaimNewAPIReviews(ctx)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	jobs[0].Review.State = "verified_no_charge"
	require.NoError(t, bill.SaveNewAPIReviews(ctx, jobs))
	for range 2 {
		res, err := bill.ApplyStagedUsageBilling(ctx, jobs[0].Key)
		require.NoError(t, err)
		require.True(t, res.Settled)
		require.Zero(t, res.Event.Command.BalanceCost)
		require.True(t, res.Event.Usage.ProcurementCostSnapshot.PerRequestZeroUsage.Waived)
	}
	_, err = r.CreateOpening(ctx, cmd.UserID, p)
	require.NoError(t, err)
	_, err = r.CreateOpening(ctx, cmd.UserID, p)
	require.Error(t, err)
	var users, sites int
	require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT count(*),(SELECT count(*) FROM subsites WHERE owner_user_id IN ($1,$2)) FROM users WHERE id IN ($1,$2) AND balance=0", cmd.UserID, other.ID).Scan(&users, &sites))
	t.Logf("after waiver and duplicate: users with zero balance=%d sites=%d", users, sites)
	require.Equal(t, 2, users)
	require.Equal(t, 2, sites)
}
