//go:build integration

package repository

import (
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSubsiteClaudeDrainFunding(t *testing.T) {
	for _, mode := range []string{"team_member", "teams_off_member", "no_membership", "teams_off", "pure_subscription", "team_free", "free_no_team", "subscription_no_team", "review_no_team"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			bill, cmd, usage, client := durableBillingFixture(t)
			settings := NewSettingRepository(client)
			require.NoError(t, settings.Set(ctx, "subsites_enabled", "true"))
			fee := "99"
			if mode == "team_free" || mode == "free_no_team" {
				fee = "0"
			}
			require.NoError(t, settings.Set(ctx, service.SettingKeySubsiteOpeningFee, fee))
			sites := service.NewSubsiteService(NewSubsiteRepository(bill.db), service.NewSettingService(settings, nil))
			config, err := sites.OpeningConfig(ctx)
			require.NoError(t, err)
			require.True(t, config.Enabled)
			member := mode == "team_member" || mode == "teams_off_member" || mode == "team_free" || mode == "pure_subscription"
			enabled := mode == "team_member" || mode == "no_membership" || mode == "team_free" || mode == "pure_subscription"
			if member {
				enableDepositTeam(t, bill.db, cmd.UserID)
			}
			teamFlag := "false"
			if enabled {
				teamFlag = "true"
			}
			require.NoError(t, settings.Set(ctx, "teams_enabled", teamFlag))
			r := &teamRepository{db: bill.db}
			keys := &service.APIKeyService{}
			keys.SetCollaboration(service.NewTeamService(r, nil, nil, service.NewSettingService(settings, nil)), nil)
			request, done, err := keys.BeginTeamRequest(ctx, &service.APIKey{ID: cmd.APIKeyID, UserID: cmd.UserID})
			require.NoError(t, err)
			defer done()
			subscription := mode == "pure_subscription" || mode == "subscription_no_team"
			require.Equal(t, member && enabled, service.TeamRequestFromContext(request).Personal())
			if subscription {
				request, err = service.BindPersonalSubscription(request, cmd.UserID)
				require.NoError(t, err)
			}
			require.NoError(t, service.ProtectClaudeStream(request))
			lease := service.TeamRequestFromContext(request)
			cmd.FundingLeaseID = lease.LeaseID()
			require.NoError(t, service.ProtectClaudeStream(request))
			require.Equal(t, cmd.FundingLeaseID, service.TeamRequestFromContext(request).LeaseID())
			if !subscription {
				require.NotEmpty(t, cmd.FundingLeaseID)
			}
			if mode == "review_no_team" {
				lease.HoldClaudeDrain()
				done()
				var status string
				require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT funding_state FROM personal_transfer_leases WHERE id=$1", cmd.FundingLeaseID).Scan(&status))
				require.Equal(t, "review", status)
			}
			var marker bool
			require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM personal_transfer_leases WHERE user_id=$1 AND claude_drain_pending)", cmd.UserID).Scan(&marker))
			t.Logf("member=%t teams=%t personal_lease=%t marker=%t", member, enabled, lease.Personal(), marker)
			in := service.SubsiteOpeningInput{SiteName: "Example", DomainMode: "none"}
			result, openErr := sites.OpenSite(ctx, cmd.UserID, in)
			ledger := func() (float64, int) {
				var balance float64
				var sites int
				require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT balance,(SELECT count(*) FROM subsites WHERE owner_user_id=$1) FROM users WHERE id=$1", cmd.UserID).Scan(&balance, &sites))
				return balance, sites
			}
			balance, rows := ledger()
			t.Logf("fee=%.2f pending=%t opening_error=%v balance=%.8f sites=%d", config.OpeningFee, marker, openErr, balance, rows)
			if mode == "team_free" || mode == "free_no_team" {
				require.NoError(t, openErr)
				require.True(t, marker)
				require.Equal(t, "none", result.Site.OpeningFeeStatus)
				require.Equal(t, 100., balance)
				require.Equal(t, 1, rows)
				return
			}
			require.Equal(t, 99., config.OpeningFee)
			if subscription {
				require.False(t, marker)
				require.NoError(t, openErr)
				require.Equal(t, "charged", result.Site.OpeningFeeStatus)
				require.Equal(t, 1., balance)
				require.Equal(t, 1, rows)
				return
			}
			const cost = 2.112
			cmd.OutputTokens, cmd.BalanceCost, cmd.APIKeyQuotaCost = 128000, cost, cost
			usage.Platform, usage.Stream = service.PlatformAnthropic, true
			usage.InputTokens, usage.OutputTokens = 0, 128000
			usage.OutputCost, usage.TotalCost, usage.RateMultiplier, usage.ActualCost = 1.92, 1.92, 1.1, cost
			before := service.AnthropicStreamSnapshot{Any: true, OutputKnown: true, Usage: service.ClaudeUsage{OutputTokens: 1}}
			final := before
			final.Final, final.DeltaOutput, final.Usage.OutputTokens = true, true, 128000
			usage.ProcurementCostSnapshot = &service.ProcurementCostSnapshot{Version: 2, Basis: "account_usage", AnthropicStream: &service.AnthropicStreamAudit{Status: "recovered", DisconnectReason: "client_context", EndReason: "final_usage", BeforeDisconnect: &before, Observed: final}}
			for i := range 2 {
				res, err := bill.ApplyUsage(ctx, &cmd, &usage)
				require.NoError(t, err)
				require.Equal(t, i == 0, res.Result.Applied)
				require.Equal(t, 128000, res.Event.Usage.OutputTokens)
			}
			after, count := ledger()
			var quota float64
			var logs int
			FlushBillingKeyQuota(t, bill.db)
			require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT quota_used,(SELECT count(*) FROM usage_logs WHERE api_key_id=$1 AND request_id=$2) FROM api_keys WHERE id=$1", cmd.APIKeyID, cmd.RequestID).Scan(&quota, &logs))
			t.Logf("after settlement and replay balance=%.8f sites=%d quota=%.8f usage_rows=%d", after, count, quota, logs)
			require.Equal(t, 1, logs)
			require.Equal(t, cost, quota)
			require.Equal(t, 97.888, after)
			require.True(t, marker)
			require.ErrorIs(t, openErr, service.ErrSubsiteClaudeDrainPending)
			require.Zero(t, count)
			require.Zero(t, rows)
			_, err = sites.OpenSite(ctx, cmd.UserID, in)
			require.ErrorIs(t, err, service.ErrSubsiteInsufficientBalance)
			require.NoError(t, settings.Set(ctx, service.SettingKeySubsiteOpeningFee, "12.34"))
			res, err := sites.OpenSite(ctx, cmd.UserID, in)
			require.NoError(t, err)
			require.Equal(t, 12.34, res.Site.OpeningFeeAmount)
			_, err = sites.OpenSite(ctx, cmd.UserID, in)
			require.Error(t, err)
			after, count = ledger()
			require.Equal(t, 85.548, after)
			require.Equal(t, 1, count)
			t.Logf("after affordable opening and duplicate balance=%.8f sites=%d", after, count)
		})
	}
}

// A fee request waiting on the applicant lock must see a newly committed
// Claude lease. Releasing one of two concurrent requests cannot unblock it.
func TestSubsiteClaudeDrainWaitsForAdmission(t *testing.T) {
	ctx := t.Context()
	bill, cmd, _, _ := durableBillingFixture(t)
	r := &teamRepository{db: bill.db}
	sites := &subsiteRepository{db: bill.db}
	barrier, err := bill.db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = barrier.Rollback() }()
	var pid int
	require.NoError(t, barrier.QueryRowContext(ctx, "SELECT pg_backend_pid() FROM users WHERE id=$1 FOR NO KEY UPDATE", cmd.UserID).Scan(&pid))
	leaseA, leaseB := uuid.NewString(), uuid.NewString()
	_, err = barrier.ExecContext(ctx, `INSERT INTO personal_transfer_leases(id,user_id,funding_state,claude_drain_pending)
		VALUES($1,$3,'active',true),($2,$3,'active',true)`, leaseA, leaseB, cmd.UserID)
	require.NoError(t, err)
	p := service.SubsiteOpeningParams{SiteName: "Site", Fee: 1}
	done := make(chan error, 1)
	go func() { _, err := sites.CreateOpening(ctx, cmd.UserID, p); done <- err }()
	require.Eventually(t, func() bool {
		var waiting bool
		err := bill.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", pid).Scan(&waiting)
		return err == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, barrier.Commit())
	require.ErrorIs(t, <-done, service.ErrSubsiteClaudeDrainPending)
	require.NoError(t, r.EndPersonalTransferLease(ctx, leaseA))
	_, err = sites.CreateOpening(ctx, cmd.UserID, p)
	require.ErrorIs(t, err, service.ErrSubsiteClaudeDrainPending)
	require.NoError(t, r.EndPersonalTransferLease(ctx, leaseB))
	_, err = sites.CreateOpening(ctx, cmd.UserID, p)
	require.NoError(t, err)
	var balance float64
	require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1", cmd.UserID).Scan(&balance))
	require.Equal(t, 99., balance)
}
