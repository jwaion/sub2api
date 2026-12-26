package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type sseRecoveryTestCache struct {
	GatewayCache
	failed  bool
	records map[string]map[string]time.Time
}

func (c *sseRecoveryTestCache) MarkOpenAISSERejectedDigests(ctx context.Context, scopes, digests []string, ttl time.Duration) error {
	if c.failed {
		<-ctx.Done()
		return ctx.Err()
	}
	for _, scope := range scopes {
		if c.records[scope] == nil {
			c.records[scope] = make(map[string]time.Time)
		}
		for _, digest := range digests {
			c.records[scope][digest] = time.Now().Add(ttl)
		}
	}
	return nil
}

func (c *sseRecoveryTestCache) GetOpenAISSERejectedDigests(ctx context.Context, scopes []string) (map[string]map[string]time.Time, error) {
	if c.failed {
		<-ctx.Done()
		return nil, errors.New("redis unavailable")
	}
	return c.records, nil
}

func TestOpenAISSERecoveryCacheRefreshExpiryAndFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := &sseRecoveryTestCache{records: make(map[string]map[string]time.Time)}
		a := NewOpenAIWSStateStore(cache)
		ctx := t.Context()
		session, shared, otherSession := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)
		both := []string{session, shared}
		first, second, third := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
		require.True(t, markOpenAISSERejectedDigests(ctx, a, []string{session}, []string{first}, time.Minute))
		b := NewOpenAIWSStateStore(cache)
		require.Contains(t, getOpenAISSERejectedDigests(ctx, b, both), first)
		time.Sleep(20 * time.Second)
		markOpenAISSERejectedDigests(ctx, a, both, []string{second}, time.Hour)
		require.Len(t, getOpenAISSERejectedDigests(ctx, b, both), 2, "a warm process must learn new shared rejections")
		hits := getOpenAISSERejectedDigests(ctx, b, []string{otherSession, shared})
		require.Contains(t, hits, second)
		require.NotContains(t, hits, first, "local-only evidence cannot cross session scopes")
		require.Empty(t, getOpenAISSERejectedDigests(ctx, b, []string{otherSession}))
		require.False(t, b.HasAnySessionInvalidEncryptedContent(), "SSE entries must not leak into other transports")
		delete(hits, second)
		cache.failed = true
		start := time.Now()
		require.True(t, markOpenAISSERejectedDigests(ctx, b, both, []string{third}, time.Minute))
		hits = getOpenAISSERejectedDigests(ctx, b, both)
		require.Equal(t, 2*openAISSECacheTimeout, time.Since(start))
		require.Len(t, hits, 3, "reads and new writes work locally during Redis outage")
		time.Sleep(45 * time.Second)
		hits = getOpenAISSERejectedDigests(ctx, b, both)
		require.NotContains(t, hits, first)
		require.Contains(t, hits, second)
		require.Contains(t, hits, third)
		time.Sleep(time.Hour)
		require.Empty(t, getOpenAISSERejectedDigests(ctx, b, both))
	})
}

func TestOpenAISSERecoveryCacheValidationAndIsolation(t *testing.T) {
	s := NewOpenAIWSStateStore(nil)
	ctx := t.Context()
	scope, valid := strings.Repeat("0", 64), strings.Repeat("a", 64)
	for _, invalid := range []string{"", "raw", valid + "x", strings.ToUpper(valid)} {
		markOpenAISSERejectedDigests(ctx, s, []string{scope, invalid}, []string{valid}, time.Hour)
		markOpenAISSERejectedDigests(ctx, s, []string{scope}, []string{invalid}, time.Hour)
	}
	require.False(t, markOpenAISSERejectedDigests(ctx, s, []string{scope}, []string{valid}, 0))
	require.False(t, markOpenAISSERejectedDigests(ctx, nil, []string{scope}, []string{valid}, time.Hour))
	require.Empty(t, getOpenAISSERejectedDigests(ctx, s, []string{scope}))
	var wg sync.WaitGroup
	for i := 0; i < OpenAISSEMaxDigestsPerScope+10; i++ {
		wg.Go(func() {
			markOpenAISSERejectedDigests(ctx, s, []string{scope}, []string{fmt.Sprintf("%064x", i)}, time.Hour)
			getOpenAISSERejectedDigests(ctx, s, []string{scope})
		})
	}
	wg.Wait()
	require.Len(t, getOpenAISSERejectedDigests(ctx, s, []string{scope}), OpenAISSEMaxDigestsPerScope)
	require.Empty(t, getOpenAISSERejectedDigests(ctx, s, []string{valid}))
}
