package repository

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestOpenAISSECacheSuspectSharedSingleUse(t *testing.T) {
	a, server := newHTTPResponseOwnerTestCache(t)
	other := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = other.Close() })
	b := &gatewayCache{rdb: other}
	ctx := t.Context()
	scope, fp := strings.Repeat("1", 64), strings.Repeat("a", 64)
	key := sseSuspectPrefix + scope
	marked, err := a.MarkOpenAISSESuspect(ctx, scope, fp, time.Minute)
	require.NoError(t, err)
	require.True(t, marked)
	require.Equal(t, []string{key}, server.Keys())
	server.FastForward(20 * time.Second)
	var wg sync.WaitGroup
	var claims, failures atomic.Int32
	for i := range 32 {
		node := []*gatewayCache{a, b}[i%2]
		wg.Go(func() {
			if marked, err := node.MarkOpenAISSESuspect(ctx, scope, fp, 30*time.Minute); marked || err != nil {
				failures.Add(1)
			}
			if taken, err := node.TakeOpenAISSESuspect(ctx, scope, fp); err != nil {
				failures.Add(1)
			} else if taken {
				claims.Add(1)
			}
		})
	}
	wg.Wait()
	require.Zero(t, failures.Load())
	require.EqualValues(t, 1, claims.Load())
	require.Equal(t, 40*time.Second, server.TTL(key))
	changed := strings.Repeat("b", 64)
	marked, err = a.MarkOpenAISSESuspect(ctx, scope, changed, time.Minute)
	require.NoError(t, err)
	require.False(t, marked, "B must not displace consumed A")
	taken, err := b.TakeOpenAISSESuspect(ctx, scope, changed)
	require.NoError(t, err)
	require.False(t, taken)
	marked, err = b.MarkOpenAISSESuspect(ctx, scope, fp, time.Minute)
	require.NoError(t, err)
	require.False(t, marked)
	taken, err = a.TakeOpenAISSESuspect(ctx, scope, fp)
	require.NoError(t, err)
	require.False(t, taken)
	server.FastForward(40 * time.Second)
	require.Empty(t, server.Keys())
	marked, err = b.MarkOpenAISSESuspect(ctx, scope, fp, time.Minute)
	require.NoError(t, err)
	require.True(t, marked)
	server.FastForward(time.Minute)
	taken, err = a.TakeOpenAISSESuspect(ctx, scope, fp)
	require.NoError(t, err)
	require.False(t, taken)
}

func TestOpenAISSECacheSuspectScopeAndFingerprint(t *testing.T) {
	c, server := newHTTPResponseOwnerTestCache(t)
	ctx := t.Context()
	scope, other := strings.Repeat("1", 64), strings.Repeat("2", 64)
	fp, changed := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, value := range []string{fp, changed} {
		marked, err := c.MarkOpenAISSESuspect(ctx, scope, value, 30*time.Minute)
		require.NoError(t, err)
		require.True(t, marked)
	}
	require.Len(t, server.Keys(), 1)
	taken, err := c.TakeOpenAISSESuspect(ctx, other, changed)
	require.NoError(t, err)
	require.False(t, taken)
	taken, err = c.TakeOpenAISSESuspect(ctx, scope, fp)
	require.NoError(t, err)
	require.False(t, taken)
	taken, err = c.TakeOpenAISSESuspect(ctx, scope, changed)
	require.NoError(t, err)
	require.True(t, taken)
}

func TestOpenAISSECacheSuspectInvalidAndUnavailable(t *testing.T) {
	c, server := newHTTPResponseOwnerTestCache(t)
	ctx := t.Context()
	scope, fp := strings.Repeat("1", 64), strings.Repeat("a", 64)
	for _, ttl := range []time.Duration{time.Minute - time.Nanosecond, 30*time.Minute + time.Nanosecond} {
		marked, err := c.MarkOpenAISSESuspect(ctx, scope, fp, ttl)
		require.ErrorIs(t, err, errSSERecoveryCache)
		require.False(t, marked)
	}
	_, err := c.MarkOpenAISSESuspect(ctx, "raw", fp, time.Minute)
	require.ErrorIs(t, err, errSSERecoveryCache)
	_, err = c.MarkOpenAISSESuspect(ctx, scope, strings.ToUpper(fp), time.Minute)
	require.ErrorIs(t, err, errSSERecoveryCache)
	_, err = c.TakeOpenAISSESuspect(ctx, scope, "raw")
	require.ErrorIs(t, err, errSSERecoveryCache)
	require.Empty(t, server.Keys())
	key := sseSuspectPrefix + scope
	require.NoError(t, server.Set(key, fp))
	taken, err := c.TakeOpenAISSESuspect(ctx, scope, fp)
	require.NoError(t, err)
	require.False(t, taken, "persistent records cannot grant replay")
	server.SetTTL(key, time.Hour)
	taken, err = c.TakeOpenAISSESuspect(ctx, scope, fp)
	require.NoError(t, err)
	require.False(t, taken)
	server.SetError("synthetic redis address")
	marked, err := c.MarkOpenAISSESuspect(ctx, scope, fp, time.Minute)
	require.ErrorIs(t, err, errSSERecoveryCache)
	require.False(t, marked)
	taken, err = c.TakeOpenAISSESuspect(ctx, scope, fp)
	require.ErrorIs(t, err, errSSERecoveryCache)
	require.False(t, taken)
	require.NotContains(t, err.Error(), "synthetic")
}
