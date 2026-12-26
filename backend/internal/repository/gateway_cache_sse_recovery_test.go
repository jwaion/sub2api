package repository

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestOpenAISSECacheSharedScopesAndExpiry(t *testing.T) {
	a, server := newHTTPResponseOwnerTestCache(t)
	other := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = other.Close() })
	b := &gatewayCache{rdb: other}
	ctx := t.Context()
	now := time.Now().Truncate(time.Second)
	server.SetTime(now)
	session, shared, otherSession := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)
	short, long := strings.Repeat("a", 64), strings.Repeat("b", 64)
	require.NoError(t, a.MarkOpenAISSERejectedDigests(ctx, []string{session, shared}, []string{long}, time.Hour))
	require.NoError(t, a.MarkOpenAISSERejectedDigests(ctx, []string{session}, []string{short}, time.Minute))
	require.ElementsMatch(t, []string{sseRecoveryPrefix + session, sseRecoveryPrefix + shared}, server.Keys())
	require.Equal(t, time.Hour, server.TTL(sseRecoveryPrefix+session))
	hits, err := b.GetOpenAISSERejectedDigests(ctx, []string{session, shared})
	require.NoError(t, err)
	require.Len(t, hits[session], 2)
	require.Contains(t, hits[shared], long)
	require.NotContains(t, hits[shared], short)
	require.WithinDuration(t, time.Now().Add(time.Minute), hits[session][short], time.Second)
	server.SetTime(now.Add(2 * time.Minute))
	server.FastForward(2 * time.Minute)
	hits, err = b.GetOpenAISSERejectedDigests(ctx, []string{session, otherSession})
	require.NoError(t, err)
	require.NotContains(t, hits[session], short)
	require.Contains(t, hits[session], long)
	require.NotContains(t, hits, otherSession)
	require.WithinDuration(t, time.Now().Add(58*time.Minute), hits[session][long], time.Second)
	server.FastForward(time.Hour)
	require.Empty(t, server.Keys())
}

func TestOpenAISSECacheBoundedAndRejectsMalformedData(t *testing.T) {
	c, server := newHTTPResponseOwnerTestCache(t)
	ctx := t.Context()
	scope := []string{strings.Repeat("0", 64)}
	const limit = service.OpenAISSEMaxDigestsPerScope
	batch := make([]string, limit)
	for i := range batch {
		batch[i] = fmt.Sprintf("%064x", i)
	}
	last := strings.Repeat("f", 64)
	require.Error(t, c.MarkOpenAISSERejectedDigests(ctx, []string{"sensitive value"}, batch, time.Hour))
	require.Error(t, c.MarkOpenAISSERejectedDigests(ctx, scope, []string{"sensitive value"}, time.Hour))
	require.Error(t, c.MarkOpenAISSERejectedDigests(ctx, scope, append(batch, last), time.Hour))
	require.Empty(t, server.Keys())
	require.NoError(t, c.MarkOpenAISSERejectedDigests(ctx, scope, batch, time.Hour))
	require.NoError(t, c.MarkOpenAISSERejectedDigests(ctx, scope, []string{last}, 2*time.Hour))
	hits, err := c.GetOpenAISSERejectedDigests(ctx, scope)
	require.NoError(t, err)
	require.Len(t, hits[scope[0]], limit)
	require.Contains(t, hits[scope[0]], last)
	require.EqualValues(t, limit, c.rdb.ZCard(ctx, sseRecoveryPrefix+scope[0]).Val())

	require.NoError(t, c.rdb.ZAdd(ctx, sseRecoveryPrefix+scope[0], redis.Z{Score: float64(time.Now().Add(3 * time.Hour).UnixMilli()), Member: "not a digest"}).Err())
	hits, err = c.GetOpenAISSERejectedDigests(ctx, scope)
	require.ErrorIs(t, err, errSSERecoveryCache)
	require.Nil(t, hits)
	server.SetError("synthetic redis address")
	err = c.MarkOpenAISSERejectedDigests(ctx, scope, []string{last}, time.Hour)
	require.ErrorIs(t, err, errSSERecoveryCache)
	require.NotContains(t, err.Error(), "synthetic")
	_, err = c.GetOpenAISSERejectedDigests(ctx, scope)
	require.ErrorIs(t, err, errSSERecoveryCache)
}
