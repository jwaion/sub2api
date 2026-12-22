//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type deferredDrainTestRepo struct {
	personalLeaseRepo
	ok     bool
	err    error
	begins int
}

func (r *deferredDrainTestRepo) BeginPersonalTransferLease(_ context.Context, _ int64, _ string, origin PersonalLeaseOrigin) (bool, error) {
	r.begins++
	if !origin.ClaudeDrainOnly {
		return false, ErrBillingServiceUnavailable
	}
	return r.ok, r.err
}

func TestClaudeDrainLazyOwner(t *testing.T) {
	for _, mode := range []string{"unselected", "subscription", "refused", "storage_error", "retry_and_handoff", "review"} {
		t.Run(mode, func(t *testing.T) {
			repo := &deferredDrainTestRepo{ok: mode != "refused"}
			repo.attempts = 1
			if mode == "storage_error" {
				repo.err = errors.New("storage unavailable")
			}
			l := &TeamRequest{repo: repo, personal: true, id: "synthetic", userID: 9, origin: PersonalLeaseOrigin{ClaudeDrainOnly: true}}
			l.refs.Store(1)
			p := &deferredClaudeLease{lease: l}
			ctx := context.WithValue(t.Context(), teamRequestContextKey{}, p)
			require.Nil(t, TeamRequestFromContext(ctx))
			require.Nil(t, NewPersonalBillingTurns(ctx))
			switch mode {
			case "unselected":
				p.release()
				require.Zero(t, repo.begins)
			case "subscription":
				_, err := BindPersonalSubscription(ctx, 99)
				require.ErrorIs(t, err, ErrBillingServiceUnavailable)
				sub, err := BindPersonalSubscription(ctx, 9)
				require.NoError(t, err)
				require.NoError(t, ProtectClaudeStream(sub))
				require.Nil(t, TeamRequestFromContext(sub))
				p.release()
				require.Zero(t, repo.begins)
			case "refused", "storage_error":
				want := repo.err
				if want == nil {
					want = ErrBillingServiceUnavailable
				}
				require.ErrorIs(t, ProtectClaudeStream(ctx), want)
				require.ErrorIs(t, ProtectClaudeStream(ctx), want)
				require.Nil(t, TeamRequestFromContext(ctx))
				require.Equal(t, 1, repo.begins)
				p.release()
			default:
				require.NoError(t, ProtectClaudeStream(ctx))
				require.NoError(t, ProtectClaudeStream(ctx))
				require.Equal(t, 1, repo.begins)
				worker := TeamRequestFromContext(CopyTeamRequestContext(ctx, t.Context()))
				require.Same(t, l, worker)
				finish := worker.Acquire()
				p.release()
				p.release()
				require.Equal(t, 1, repo.attempts)
				if mode == "review" {
					worker.HoldClaudeDrain()
				}
				finish()
				finish()
				if mode == "retry_and_handoff" {
					require.Equal(t, 2, repo.attempts)
					require.Zero(t, repo.reviews)
					return
				}
				require.Equal(t, 1, repo.reviews)
			}
			require.Equal(t, 1, repo.attempts)
		})
	}
}
