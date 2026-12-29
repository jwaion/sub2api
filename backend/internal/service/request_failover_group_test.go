//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRequestFailoverRetryRespectsGroup(t *testing.T) {
	for _, tc := range []struct {
		name      string
		effective int64
		next      int64
		retry     bool
	}{
		{"no session, another group", 0, 12, false},
		{"no session, same group", 0, 11, true},
		{"no group on fallback", 0, 0, false},
		{"routed account cannot return to original group", 12, 11, false},
		{"same effective group after routing", 12, 12, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := enabledTestFailover()
			pool := &failoverPool{accounts: []Account{*relayTestAccount(1, "https://relay.example")}}
			first := pool.choice(nil)
			first.groupID, first.conversation = 11, ""
			if tc.effective != 0 {
				pick := first.pick
				first.pick = func(ctx context.Context, excluded map[int64]struct{}) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error) {
					result, decision, err := pick(ctx, excluded)
					if result != nil {
						result.EffectiveGroup = &Group{ID: tc.effective}
					}
					return result, decision, err
				}
			}
			selected, _, err := state.choose(t.Context(), first)
			require.NoError(t, err)
			selected.ReleaseFunc()
			state.RecordFailure(1, upstreamFailure(http.StatusBadGateway), false)

			// A fallback group may have no candidates at all. It must never
			// acquire a slot using the previous group's cached selection.
			empty := &failoverPool{}
			next := empty.choice(nil)
			next.groupID, next.conversation = tc.next, ""
			selected, _, err = state.choose(t.Context(), next)
			if tc.retry {
				require.NoError(t, err)
				require.Equal(t, []int64{1}, empty.acquired)
				require.EqualValues(t, 1, selected.Account.ID)
				selected.ReleaseFunc()
				return
			}
			require.ErrorIs(t, err, ErrNoAvailableAccounts)
			require.Nil(t, selected)
			require.Empty(t, empty.acquired)
		})
	}
}
