package repository

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAnthropicDrainRedisNeverReadmitsRemovedSlots(t *testing.T) {
	cache, server := newDedicatedAPIKeyTTLCache(t, 30)
	ctx := t.Context()
	now := time.Unix(1_800_000_000, 0)
	for _, kind := range []string{"user", "account"} {
		acquire := cache.AcquireUserSlot
		release := cache.ReleaseUserSlot
		key := userSlotKey(7)
		if kind == "account" {
			acquire = cache.AcquireAccountSlot
			release = cache.ReleaseAccountSlot
			key = accountSlotKey(7)
		}
		acquired, err := acquire(ctx, 7, 1, "original")
		require.NoError(t, err)
		require.True(t, acquired)
		for range 5 {
			now = now.Add(4 * time.Minute)
			server.FastForward(4 * time.Minute)
			server.SetTime(now)
			held, err := cache.RefreshDrainingSlot(ctx, kind, 7, "original")
			require.NoError(t, err)
			require.True(t, held)
			require.Equal(t, 15*time.Minute, server.TTL(key).Round(time.Second))
			other, err := acquire(ctx, 7, 1, "replacement")
			require.NoError(t, err)
			require.False(t, other)
		}
		require.NoError(t, release(ctx, 7, "original"))
		held, err := cache.RefreshDrainingSlot(ctx, kind, 7, "original")
		require.NoError(t, err)
		require.False(t, held)
		acquired, err = acquire(ctx, 7, 1, "replacement")
		require.NoError(t, err)
		require.True(t, acquired)
	}
}
