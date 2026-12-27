package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

var _ service.OpenAISSESuspectCache = (*gatewayCache)(nil)

const (
	sseSuspectPrefix = "openai_sse_suspect:v1:"
	sseSuspectMaxTTL = service.MaxOpenAISSERecoverySuspectTTLMinutes * time.Minute
)

// One session key holds either a pending fingerprint or the same fingerprint
// prefixed with "!" after consumption. Once consumed, even a different
// fingerprint cannot replace it before expiry (A -> B -> A).
var markSSESuspect = redis.NewScript(`
local current = redis.call('GET', KEYS[1])
if current and (current == ARGV[1] or string.sub(current, 1, 1) == '!') then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return 1
`)

var takeSSESuspect = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
local ttl = redis.call('PTTL', KEYS[1])
if ttl <= 0 or ttl > tonumber(ARGV[2]) then return 0 end
redis.call('SET', KEYS[1], '!' .. ARGV[1], 'KEEPTTL')
return 1
`)

func (c *gatewayCache) MarkOpenAISSESuspect(ctx context.Context, scope, fingerprint string, ttl time.Duration) (bool, error) {
	if ttl < time.Minute || ttl > sseSuspectMaxTTL {
		return false, errSSERecoveryCache
	}
	return c.runSSESuspect(ctx, markSSESuspect, scope, fingerprint, ttl)
}

func (c *gatewayCache) TakeOpenAISSESuspect(ctx context.Context, scope, fingerprint string) (bool, error) {
	return c.runSSESuspect(ctx, takeSSESuspect, scope, fingerprint, sseSuspectMaxTTL)
}

func (c *gatewayCache) runSSESuspect(ctx context.Context, script *redis.Script, scope, fingerprint string, ttl time.Duration) (bool, error) {
	if c == nil || c.rdb == nil || ctx == nil || !service.ValidOpenAISSECacheHashes([]string{scope, fingerprint}, 2) {
		return false, errSSERecoveryCache
	}
	n, err := script.Run(ctx, c.rdb, []string{sseSuspectPrefix + scope}, fingerprint, ttl.Milliseconds()).Int()
	if err != nil || (n != 0 && n != 1) {
		return false, errSSERecoveryCache
	}
	return n == 1, nil
}
