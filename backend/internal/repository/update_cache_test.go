package repository

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestUpdateCacheIgnoresLegacyReleaseSource(t *testing.T) {
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()
	cache := NewUpdateCache(rdb)
	require.NoError(t, rdb.Set(ctx, "update:latest", "upstream", time.Minute).Err())
	_, err := cache.GetUpdateInfo(ctx)
	require.ErrorIs(t, err, redis.Nil)
	require.NoError(t, cache.SetUpdateInfo(ctx, "fork", time.Minute))
	value, err := rdb.Get(ctx, "update:latest:jwaion/sub2api").Result()
	require.NoError(t, err)
	require.Equal(t, "fork", value)
}
