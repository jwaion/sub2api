//go:build integration

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

// A video quote reserves an exact amount before the SQL hold takes over.
// An opening may spend the remainder, but must not break the handoff.
func TestOpeningVideoHandoff(t *testing.T) {
	for _, tc := range []struct {
		name              string
		fee               float64
		heldFirst, reject bool
		remaining         float64
	}{
		{"above", 8.01, false, true, 8},
		{"exact", 8, false, false, 0},
		{"held", 8, true, false, 0},
		{"free", 0, false, false, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, bill, v, user := videoPrechargeFixture(t)
			team := enableDepositTeam(t, bill.db, user.ID)
			r := &teamRepository{db: bill.db}
			keys := &service.APIKeyService{}
			keys.SetCollaboration(service.NewTeamService(r, nil, nil, service.NewSettingService(&teamDepositSettings{db: bill.db}, nil)), nil)
			req, done, err := keys.BeginTeamRequest(ctx, &service.APIKey{ID: v.Task.APIKeyID, UserID: user.ID})
			require.NoError(t, err)
			defer done()
			lease := service.TeamRequestFromContext(req)
			require.True(t, lease.Personal())
			require.NoError(t, lease.ReservePersonalCharge(ctx, user.ID, v.Amount))
			preview, err := r.PreviewTeamDeposit(ctx, team, user.ID)
			require.NoError(t, err)
			require.Equal(t, 2., preview.Reserved)
			require.Equal(t, 8., preview.Available)
			video := &videoTaskRepository{db: bill.db}
			if tc.heldFirst {
				require.NoError(t, video.ReserveVideo(req, v, "fixture-video"))
			}
			open := &subsiteRepository{db: bill.db}
			_, openErr := open.CreateOpening(ctx, user.ID, service.SubsiteOpeningParams{SiteName: "Test", Fee: tc.fee})
			var holdErr error
			if !tc.heldFirst {
				holdErr = video.ReserveVideo(req, v, "fixture-video")
			}
			var balance, frozen float64
			var count, leases int
			require.NoError(t, bill.db.QueryRowContext(ctx, `SELECT balance, frozen_balance,
                (SELECT count(*) FROM subsites WHERE owner_user_id=$1),
                (SELECT count(*) FROM personal_transfer_leases WHERE user_id=$1)
                FROM users WHERE id=$1`, user.ID).Scan(&balance, &frozen, &count, &leases))
			t.Logf("fee=%.2f reserved=%.2f available=%.2f open=%v hold=%v balance=%.8f frozen=%.8f sites=%d leases=%d", tc.fee, preview.Reserved, preview.Available, openErr, holdErr, balance, frozen, count, leases)
			require.NoError(t, holdErr)
			require.Equal(t, 2., frozen)
			require.Zero(t, leases)
			require.Equal(t, tc.remaining, balance)
			if tc.reject {
				require.ErrorIs(t, openErr, service.ErrSubsiteInsufficientBalance)
				require.Zero(t, count)
			} else {
				require.NoError(t, openErr)
				require.Equal(t, 1, count)
			}
			require.NoError(t, video.BeginVideoDispatch(ctx, v.Task.ID))
			require.NoError(t, video.AcceptVideo(ctx, v.Task.ID, "fixture-video"))
			require.NoError(t, video.ObserveVideo(ctx, v.Task.ID, "completed"))
			for range 2 {
				require.NoError(t, video.FinalizeVideo(ctx, v.Task.ID))
			}
			var logs int
			require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT balance,frozen_balance,(SELECT count(*) FROM usage_logs WHERE user_id=$1) FROM users WHERE id=$1", user.ID).Scan(&balance, &frozen, &logs))
			require.Equal(t, tc.remaining, balance)
			require.Zero(t, frozen)
			require.Equal(t, 1, logs)
		})
	}
}

// A staged command replaces its own reservation, never another request's.
func TestOpeningStagedReservation(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		reserved, extra, fee float64
		reject               bool
	}{
		{"same", 1, 0, 99, false},
		{"remainder", 2, 0, 98, false},
		{"remainder_above", 2, 0, 98.01, true},
		{"other_request", 1, 2, 97.01, true},
		{"other_exact", 1, 2, 97, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			bill, cmd, usage, _ := durableBillingFixture(t)
			team := enableDepositTeam(t, bill.db, cmd.UserID)
			r := &teamRepository{db: bill.db}
			reserve := func(amount float64) string {
				t.Helper()
				id := uuid.NewString()
				ok, err := r.BeginPersonalTransferLease(ctx, cmd.UserID, id, service.PersonalLeaseOrigin{APIKeyID: cmd.APIKeyID, Turn: 1})
				require.NoError(t, err)
				require.True(t, ok)
				require.NoError(t, r.ReservePersonalTransfer(ctx, cmd.UserID, id, decimal.NewFromFloat(amount)))
				return id
			}
			cmd.FundingLeaseID = reserve(tc.reserved)
			var other string
			if tc.extra > 0 {
				other = reserve(tc.extra)
			}
			require.NoError(t, bill.StageUsageBilling(ctx, &cmd, &usage))
			preview, err := r.PreviewTeamDeposit(ctx, team, cmd.UserID)
			require.NoError(t, err)
			require.Equal(t, 100-tc.reserved-tc.extra, preview.Available)
			open := &subsiteRepository{db: bill.db}
			_, opening := open.CreateOpening(ctx, cmd.UserID, service.SubsiteOpeningParams{SiteName: "Test", Fee: tc.fee})
			key := service.UsageBillingEventKey{RequestID: cmd.RequestID, APIKeyID: cmd.APIKeyID}
			for range 2 {
				res, err := bill.ApplyStagedUsageBilling(ctx, key)
				require.NoError(t, err)
				require.True(t, res.Settled)
			}
			if other != "" {
				require.NoError(t, r.EndPersonalTransferLease(ctx, other))
			}
			var balance float64
			var count, logs int
			require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT balance,(SELECT count(*) FROM subsites WHERE owner_user_id=$1),(SELECT count(*) FROM usage_logs WHERE user_id=$1) FROM users WHERE id=$1", cmd.UserID).Scan(&balance, &count, &logs))
			t.Logf("fee=%.2f available=%.2f open=%v balance=%.8f sites=%d logs=%d", tc.fee, preview.Available, opening, balance, count, logs)
			require.Equal(t, 1, logs)
			if tc.reject {
				require.ErrorIs(t, opening, service.ErrSubsiteInsufficientBalance)
				require.Zero(t, count)
				require.Equal(t, 99., balance)
			} else {
				require.NoError(t, opening)
				require.Equal(t, 1, count)
				require.Equal(t, 99-tc.fee, balance)
			}
		})
	}
}
