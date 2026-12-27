package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpenAISSERecoverySuspectLocalLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		s := NewOpenAIWSStateStore(nil)
		first, other := strings.Repeat("1", 64), strings.Repeat("2", 64)
		fp, changed := strings.Repeat("a", 64), strings.Repeat("b", 64)
		require.True(t, markOpenAISSESuspect(ctx, s, first, fp, time.Minute))
		require.False(t, takeOpenAISSESuspect(ctx, s, other, fp))
		require.False(t, takeOpenAISSESuspect(ctx, s, first, changed))
		require.Empty(t, getOpenAISSERejectedDigests(ctx, s, []string{first}))
		require.False(t, s.HasAnySessionInvalidEncryptedContent())
		require.True(t, markOpenAISSESuspect(ctx, s, other, fp, time.Minute))
		time.Sleep(30 * time.Second)
		require.False(t, markOpenAISSESuspect(ctx, s, other, fp, 30*time.Minute))
		require.True(t, takeOpenAISSESuspect(ctx, s, first, fp))
		require.False(t, markOpenAISSESuspect(ctx, s, first, changed, 30*time.Minute), "B must not displace consumed A")
		require.False(t, takeOpenAISSESuspect(ctx, s, first, changed))
		require.False(t, markOpenAISSESuspect(ctx, s, first, fp, 30*time.Minute))
		require.False(t, takeOpenAISSESuspect(ctx, s, first, fp))
		time.Sleep(30 * time.Second)
		require.False(t, takeOpenAISSESuspect(ctx, s, other, fp), "an unconsumed duplicate must expire on schedule")
		require.True(t, markOpenAISSESuspect(ctx, s, first, fp, time.Minute), "the consumed marker must also expire")
		require.True(t, markOpenAISSESuspect(ctx, s, first, changed, 30*time.Minute))
		require.False(t, takeOpenAISSESuspect(ctx, s, first, fp))
		require.True(t, takeOpenAISSESuspect(ctx, s, first, changed))
	})
}

func TestOpenAISSERecoverySuspectLocalConcurrentClaim(t *testing.T) {
	ctx := t.Context()
	s := NewOpenAIWSStateStore(nil)
	scope, fp := strings.Repeat("1", 64), strings.Repeat("a", 64)
	var wg sync.WaitGroup
	var marked, taken atomic.Int32
	for range 64 {
		wg.Go(func() {
			if markOpenAISSESuspect(ctx, s, scope, fp, time.Minute) {
				marked.Add(1)
			}
			if takeOpenAISSESuspect(ctx, s, scope, fp) {
				taken.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, marked.Load())
	require.EqualValues(t, 1, taken.Load())
}

func TestOpenAISSERecoverySuspectLocalBounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		s := NewOpenAIWSStateStore(nil)
		scope, fp := strings.Repeat("0", 64), strings.Repeat("a", 64)
		require.False(t, markOpenAISSESuspect(ctx, nil, scope, fp, time.Minute))
		require.False(t, takeOpenAISSESuspect(ctx, nil, scope, fp))
		require.False(t, markOpenAISSESuspect(ctx, s, "raw", fp, time.Minute))
		require.False(t, markOpenAISSESuspect(ctx, s, scope, strings.ToUpper(fp), time.Minute))
		require.False(t, markOpenAISSESuspect(ctx, s, scope, fp, time.Minute-time.Nanosecond))
		require.False(t, markOpenAISSESuspect(ctx, s, scope, fp, 30*time.Minute+time.Nanosecond))
		for i := range openAISSEMaxLocalScopes {
			require.True(t, markOpenAISSESuspect(ctx, s, fmt.Sprintf("%064x", i), fp, time.Minute))
		}
		require.True(t, takeOpenAISSESuspect(ctx, s, scope, fp))
		require.False(t, markOpenAISSESuspect(ctx, s, fp, fp, time.Minute), "capacity must not evict an active record")
		require.False(t, markOpenAISSESuspect(ctx, s, scope, fp, time.Minute))
		time.Sleep(time.Minute)
		require.True(t, markOpenAISSESuspect(ctx, s, fp, fp, time.Minute))
	})
}

type sseSuspectTestCache struct {
	GatewayCache
	failed  bool
	pending bool
}

func (c *sseSuspectTestCache) MarkOpenAISSESuspect(ctx context.Context, scope, fingerprint string, ttl time.Duration) (bool, error) {
	if c.failed {
		<-ctx.Done()
		return true, ctx.Err()
	}
	c.pending = true
	return true, nil
}

func (c *sseSuspectTestCache) TakeOpenAISSESuspect(ctx context.Context, scope, fingerprint string) (bool, error) {
	if c.failed {
		<-ctx.Done()
		return true, ctx.Err()
	}
	taken := c.pending
	c.pending = false
	return taken, nil
}

func TestOpenAISSERecoverySuspectSharedAuthority(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		cache := &sseSuspectTestCache{}
		a, b := NewOpenAIWSStateStore(cache), NewOpenAIWSStateStore(cache)
		scope, fp := strings.Repeat("1", 64), strings.Repeat("a", 64)
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		require.True(t, markOpenAISSESuspect(ctx, a, scope, fp, time.Minute))
		require.False(t, takeOpenAISSESuspect(canceled, b, scope, fp))
		cache.failed = true
		start := time.Now()
		require.False(t, takeOpenAISSESuspect(ctx, a, scope, fp))
		require.False(t, markOpenAISSESuspect(canceled, b, scope, fp, time.Minute))
		require.Equal(t, 2*openAISSECacheTimeout, time.Since(start))
		cache.failed = false
		require.True(t, takeOpenAISSESuspect(ctx, b, scope, fp))
		require.False(t, takeOpenAISSESuspect(ctx, a, scope, fp))
		for _, store := range []OpenAIWSStateStore{a, b} {
			local, ok := store.(*defaultOpenAIWSStateStore)
			require.True(t, ok)
			require.Empty(t, local.sseSuspect.scopes)
		}
	})
}
