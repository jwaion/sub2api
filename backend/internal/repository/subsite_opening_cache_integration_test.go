//go:build integration

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestOpeningCachedAdmission(t *testing.T) {
	for _, mode := range []string{"charge", "refund", "free", "rejected", "activated", "duplicate", "partial"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			bill, cmd, _, client := durableBillingFixture(t)
			cache := NewBillingCache(testRedis(t))
			gate := service.NewBillingCacheService(cache, NewUserRepository(client, bill.db), nil, nil, nil, nil, &config.Config{}, nil)
			t.Cleanup(gate.Stop)
			settings := NewSettingRepository(client)
			require.NoError(t, settings.Set(ctx, "subsites_enabled", "true"))
			fee := "100"
			switch mode {
			case "partial":
				fee = "99"
			case "free":
				fee = "0"
			case "rejected":
				fee = "100.01"
			}
			require.NoError(t, settings.Set(ctx, service.SettingKeySubsiteOpeningFee, fee))
			repo := ProvideSubsiteRepository(bill.db, cache)
			sites := service.NewSubsiteService(repo, service.NewSettingService(settings, nil))
			require.NoError(t, cache.SetUserBalance(ctx, cmd.UserID, 100))
			require.NoError(t, cache.SetUserBalance(ctx, cmd.UserID+1, 37))
			in := service.SubsiteOpeningInput{SiteName: "Trial", AdminPassword: uuid.NewString(), DomainMode: "none"}
			opened, err := sites.OpenSite(ctx, cmd.UserID, in)
			want, changed := 0., true
			if mode == "rejected" {
				require.ErrorIs(t, err, service.ErrSubsiteInsufficientBalance)
				want, changed = 100, false
			} else {
				require.NoError(t, err)
				switch mode {
				case "refund", "activated", "duplicate":
					// Model a reader that cached the new balance before an admin action.
					require.NoError(t, cache.SetUserBalance(ctx, cmd.UserID, 0))
					if mode == "activated" {
						require.NoError(t, repo.SetStatus(ctx, opened.Site.ID, "active"))
						changed = false
					}
					require.NoError(t, repo.SetStatus(ctx, opened.Site.ID, "closed"))
					if mode != "activated" {
						want = 100
					}
					if mode == "duplicate" {
						require.NoError(t, cache.SetUserBalance(ctx, cmd.UserID, want))
						require.Error(t, repo.SetStatus(ctx, opened.Site.ID, "closed"))
						changed = false
					}
				case "free":
					want, changed = 100, false
				case "partial":
					want = 1
				}
			}
			var stored float64
			require.NoError(t, bill.db.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1", cmd.UserID).Scan(&stored))
			require.Equal(t, want, stored)
			other, err := cache.GetUserBalance(ctx, cmd.UserID+1)
			require.NoError(t, err)
			require.Equal(t, 37., other)
			_, cacheErr := cache.GetUserBalance(ctx, cmd.UserID)
			available, err := gate.GetUserBalance(ctx, cmd.UserID)
			require.NoError(t, err)
			admission := gate.CheckBillingEligibility(ctx, &service.User{ID: cmd.UserID, Status: service.StatusActive}, nil, nil, nil, service.PlatformAnthropic)
			t.Logf("mode=%s fee=%s database=%.8f cached=%t gateway=%.8f eligibility=%v", mode, fee, stored, cacheErr == nil, available, admission)
			require.Equal(t, stored, available)
			require.Equal(t, changed, cacheErr != nil)
			if want == 0 {
				require.ErrorIs(t, admission, service.ErrInsufficientBalance)
			} else {
				require.NoError(t, admission)
			}
		})
	}
}
