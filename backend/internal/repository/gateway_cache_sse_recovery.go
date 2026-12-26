package repository

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

var _ service.OpenAISSERecoveryCache = (*gatewayCache)(nil)

var errSSERecoveryCache = errors.New("SSE recovery cache unavailable")

// Both scopes fit in one Redis cluster slot. Each sorted-set score is that
// member's own expiry; adding another digest does not renew other members.
const sseRecoveryPrefix = "{openai_sse_rejections:v1}:"

func sseRecoveryKeys(scopes []string) []string {
	keys := make([]string, len(scopes))
	for i, scope := range scopes {
		keys[i] = sseRecoveryPrefix + scope
	}
	return keys
}

const sseRecoveryClock = `
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
`

var markSSERejections = redis.NewScript(sseRecoveryClock + `
local expiry = now + tonumber(ARGV[1])
for _, key in ipairs(KEYS) do
    redis.call('ZREMRANGEBYSCORE', key, '-inf', now)
    for i = 3, #ARGV do redis.call('ZADD', key, expiry, ARGV[i]) end
    redis.call('ZREMRANGEBYRANK', key, 0, -tonumber(ARGV[2])-1)
    local latest = redis.call('ZREVRANGE', key, 0, 0, 'WITHSCORES')
    redis.call('PEXPIRE', key, tonumber(latest[2]) - now)
end
return 1
`)

var getSSERejections = redis.NewScript(sseRecoveryClock + `
local result = {}
for i, key in ipairs(KEYS) do
    local items = redis.call('ZREVRANGEBYSCORE', key, '+inf', now + 1, 'WITHSCORES', 'LIMIT', 0, ARGV[1])
    for j = 1, #items, 2 do
        table.insert(result, tostring(i))
        table.insert(result, items[j])
        table.insert(result, tostring(tonumber(items[j+1]) - now))
    end
end
return result
`)

func (c *gatewayCache) MarkOpenAISSERejectedDigests(ctx context.Context, scopes, digests []string, ttl time.Duration) error {
	if c == nil || c.rdb == nil || !service.ValidOpenAISSECacheHashes(scopes, 2) ||
		!service.ValidOpenAISSECacheHashes(digests, service.OpenAISSEMaxDigestsPerScope) ||
		ttl < time.Millisecond || ttl > service.MaxOpenAISSERecoveryTTLHours*time.Hour {
		return errSSERecoveryCache
	}
	args := []any{ttl.Milliseconds(), service.OpenAISSEMaxDigestsPerScope}
	for _, digest := range digests {
		args = append(args, digest)
	}
	if err := markSSERejections.Run(ctx, c.rdb, sseRecoveryKeys(scopes), args...).Err(); err != nil {
		return errSSERecoveryCache
	}
	return nil
}

func (c *gatewayCache) GetOpenAISSERejectedDigests(ctx context.Context, scopes []string) (map[string]map[string]time.Time, error) {
	if c == nil || c.rdb == nil || !service.ValidOpenAISSECacheHashes(scopes, 2) {
		return nil, errSSERecoveryCache
	}
	// Measure remaining retention against Redis TIME. Count transit against
	// the local retention so fetching a record never extends its lifetime.
	start := time.Now()
	flat, err := getSSERejections.Run(ctx, c.rdb, sseRecoveryKeys(scopes), service.OpenAISSEMaxDigestsPerScope).StringSlice()
	if err != nil || len(flat)%3 != 0 {
		return nil, errSSERecoveryCache
	}
	if len(flat) == 0 {
		return nil, nil
	}
	records := make(map[string]map[string]time.Time, len(scopes))
	for i := 0; i < len(flat); i += 3 {
		index, idxErr := strconv.Atoi(flat[i])
		ms, ttlErr := strconv.ParseInt(flat[i+2], 10, 64)
		if idxErr != nil || index < 1 || index > len(scopes) || !service.ValidOpenAISSECacheHashes(flat[i+1:i+2], 1) ||
			ttlErr != nil || ms <= 0 || ms > (service.MaxOpenAISSERecoveryTTLHours*time.Hour).Milliseconds() {
			return nil, errSSERecoveryCache
		}
		scope := scopes[index-1]
		if records[scope] == nil {
			records[scope] = make(map[string]time.Time)
		}
		records[scope][flat[i+1]] = start.Add(time.Duration(ms) * time.Millisecond)
	}
	return records, nil
}
