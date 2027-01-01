//go:build integration

package repository

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestReceiptReviewJournal(t *testing.T) {
	ctx := context.Background()
	repo, cmd, usage, _ := durableBillingFixture(t)
	db := repo.db
	stamp := time.Now().Add(-4 * time.Minute).Unix()
	price := 1.0
	cmd.QuotedActualCost = &price
	cmd.ReviewAccountFingerprint = "snapshot"
	mode := "per_request"
	usage.BillingMode = &mode
	usage.InputTokens = 0
	usage.Stream = true
	usage.CreatedAt = time.Unix(stamp, 0)
	key := func(i int) service.UsageBillingEventKey {
		return service.UsageBillingEventKey{RequestID: fmt.Sprintf("receipt-%d", i), APIKeyID: cmd.APIKeyID}
	}
	for i := range 6 {
		c, u := cmd, usage
		c.RequestID = key(i).RequestID
		u.RequestID = c.RequestID
		order := fmt.Sprintf("2026010203040512345678901234567AbCdEfG%d", i)
		u.ProcurementCostSnapshot = &service.ProcurementCostSnapshot{Version: 2, PerRequestZeroUsage: &service.PerRequestZeroUsageAudit{
			Mode: "review_failed", Decision: "review_pending", Failure: "upstream_error", RequestID: order, Source: "new_api", StartedAt: stamp - 10, EndedAt: stamp,
			Attempts: []service.NewAPIRequestAttempt{{RequestID: order, StartedAt: stamp - 10, Status: 200}},
		}}
		require.NoError(t, repo.StageUsageBilling(ctx, &c, &u))
		require.NoError(t, repo.StageUsageBilling(ctx, &c, &u))
	}
	var balance, quota float64
	readWallet := func(want float64) {
		require.NoError(t, db.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1", cmd.UserID).Scan(&balance))
		FlushBillingKeyQuota(t, db)
		require.NoError(t, db.QueryRowContext(ctx, "SELECT quota_used FROM api_keys WHERE id=$1", cmd.APIKeyID).Scan(&quota))
		require.Equal(t, want, balance)
		require.Equal(t, 100-want, quota)
	}
	readWallet(100)
	due, err := repo.PendingUsageBilling(ctx, 64)
	require.NoError(t, err)
	require.Empty(t, due)
	claimed, err := repo.ClaimNewAPIReviews(ctx)
	require.NoError(t, err)
	require.Empty(t, claimed)
	_, err = db.ExecContext(ctx, "UPDATE usage_billing_events SET staged_at=NOW()-INTERVAL '90 seconds'")
	require.NoError(t, err)
	jobs, err := repo.ClaimNewAPIReviews(ctx)
	require.NoError(t, err)
	require.Len(t, jobs, 6)
	second, err := repo.ClaimNewAPIReviews(ctx)
	require.NoError(t, err)
	require.Empty(t, second)
	var first []service.NewAPIReceiptJob
	win1 := service.NewAPIReceiptWindow{Oldest: stamp - 60, Newest: stamp + 40, CheckedAt: stamp + 60}
	win2 := service.NewAPIReceiptWindow{Oldest: stamp - 50, Newest: stamp + 130, CheckedAt: stamp + 140}
	for _, j := range jobs {
		if j.Key == key(5) {
			continue
		} // simulate crash before saving
		j.Review = service.NewAPIReceiptReview{State: "once", Windows: []service.NewAPIReceiptWindow{win1}}
		if j.Key == key(4) {
			j.Review = service.NewAPIReceiptReview{State: "lookup_failed"}
		}
		first = append(first, j)
	}
	require.NoError(t, repo.SaveNewAPIReviews(ctx, first))
	// A fresh process obtains the next observations. Re-delivering round one
	// while round two is in flight must not overwrite that claim.
	restart := &usageBillingRepository{db: db}
	second, err = restart.ClaimNewAPIReviews(ctx)
	require.NoError(t, err)
	require.Len(t, second, 4)
	require.NoError(t, repo.SaveNewAPIReviews(ctx, first))
	for i := range second {
		j := &second[i]
		require.Equal(t, []service.NewAPIReceiptWindow{win1}, j.Review.Windows)
		j.Review.State = "missing_twice"
		if j.Key == key(2) {
			j.Review.State = "charged"
			continue
		}
		j.Review.Windows = append(j.Review.Windows, win2)
	}
	require.NoError(t, restart.SaveNewAPIReviews(ctx, second))
	readWallet(100)
	due, err = restart.PendingUsageBilling(ctx, 64)
	require.NoError(t, err)
	require.Len(t, due, 5)
	_, err = db.ExecContext(ctx, "UPDATE usage_billing_events SET next_attempt_at=NOW()-INTERVAL '1 second' WHERE request_id=$1", key(5).RequestID)
	require.NoError(t, err)
	// Mixed batch: a waiver and a charge, plus an expired review with no proof.
	out, err := restart.applyStagedUsageBillingBatch(ctx, strconv.FormatInt(cmd.UserID, 10), []service.UsageBillingEventKey{key(1), key(2), key(5)})
	require.NoError(t, err)
	require.Len(t, out, 3)
	require.Zero(t, out[0].Event.Command.BalanceCost)
	require.Equal(t, 1.0, out[1].Event.Command.BalanceCost)
	require.Equal(t, 1.0, out[2].Event.Command.BalanceCost)
	readWallet(98)
	var wg sync.WaitGroup
	for _, r := range []*usageBillingRepository{repo, restart} {
		for i := range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				res, err := r.ApplyStagedUsageBilling(ctx, key(i))
				if err != nil {
					t.Errorf("recover %d: %v", i, err)
					return
				}
				if !res.Settled {
					t.Errorf("unsettled %d", i)
				}
			}()
		}
	}
	wg.Wait()
	readWallet(97)
	for i := range 6 {
		var original, actual, quoted, canonical float64
		var waived, excluded, matched bool
		var decision string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT (e.payload#>>'{command,BalanceCost}')::numeric,u.actual_cost,q.quoted_actual_cost,
		q.canonical_actual_cost,(u.procurement_cost_snapshot::jsonb#>>'{per_request_zero_usage,waived}')::boolean,
		u.sla_excluded,q.request_fingerprint=d.request_fingerprint AND q.request_fingerprint=e.request_fingerprint,
		u.procurement_cost_snapshot::jsonb#>>'{per_request_zero_usage,decision}'
		FROM usage_logs u JOIN usage_billing_events e USING(request_id,api_key_id)
		JOIN usage_billing_quotes q USING(request_id,api_key_id) JOIN usage_billing_dedup d USING(request_id,api_key_id)
		WHERE u.request_id=$1 AND u.api_key_id=$2`, key(i).RequestID, key(i).APIKeyID).Scan(&original, &actual, &quoted, &canonical, &waived, &excluded, &matched, &decision))
		require.Equal(t, 1., original)
		require.True(t, matched)
		wantFree := i == 0 || i == 1 || i == 3
		require.Equal(t, wantFree, waived)
		require.Equal(t, wantFree, excluded)
		require.Equal(t, actual, canonical)
		require.Equal(t, actual, quoted)
		if wantFree {
			require.Zero(t, actual)
			require.Equal(t, "missing_log_free", decision)
		} else {
			require.Equal(t, 1., actual)
		}
		require.NoError(t, restart.AcknowledgeUsageBillingCache(ctx, key(i)))
	}
	// Never rewrite a finalized decision, even if an old worker finishes late.
	require.NoError(t, repo.SaveNewAPIReviews(ctx, second))
	readWallet(97)
	due, err = repo.PendingUsageBilling(ctx, 64)
	require.NoError(t, err)
	require.Empty(t, due)
}
