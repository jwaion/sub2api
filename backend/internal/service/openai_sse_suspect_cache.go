package service

import (
	"context"
	"sync"
	"time"
)

// OpenAISSESuspectCache is optional on GatewayCache. A suspect history may
// be used once across all nodes. A new fingerprint can replace a pending
// one, but a consumed session stays closed until the original expiry.
type OpenAISSESuspectCache interface {
	MarkOpenAISSESuspect(ctx context.Context, scope, fingerprint string, ttl time.Duration) (bool, error)
	TakeOpenAISSESuspect(ctx context.Context, scope, fingerprint string) (bool, error)
}

type openAISSESuspectRecord struct {
	fingerprint string
	expiresAt   time.Time
	consumed    bool
}

type openAISSESuspectMemory struct {
	mu     sync.Mutex
	scopes map[string]openAISSESuspectRecord
}

func markOpenAISSESuspect(ctx context.Context, store OpenAIWSStateStore, scope, fingerprint string, ttl time.Duration) bool {
	s, _ := store.(*defaultOpenAIWSStateStore)
	if s == nil || ctx == nil || !ValidOpenAISSECacheHashes([]string{scope, fingerprint}, 2) ||
		ttl < time.Minute || ttl > MaxOpenAISSERecoverySuspectTTLMinutes*time.Minute {
		return false
	}
	if cache, ok := s.cache.(OpenAISSESuspectCache); ok {
		// A reconnect may race the original stream's cancellation.
		cacheCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openAISSECacheTimeout)
		defer cancel()
		marked, err := cache.MarkOpenAISSESuspect(cacheCtx, scope, fingerprint, ttl)
		return err == nil && marked
	}
	m := &s.sseSuspect
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	record, exists := m.scopes[scope]
	if exists && record.expiresAt.After(now) && (record.consumed || record.fingerprint == fingerprint) {
		return false
	}
	if !exists && len(m.scopes) >= openAISSEMaxLocalScopes {
		// Evicting a live consumed record would allow it to be granted again.
		for key, old := range m.scopes {
			if !old.expiresAt.After(now) {
				delete(m.scopes, key)
			}
		}
		if len(m.scopes) >= openAISSEMaxLocalScopes {
			return false
		}
	}
	if m.scopes == nil {
		m.scopes = make(map[string]openAISSESuspectRecord)
	}
	m.scopes[scope] = openAISSESuspectRecord{fingerprint: fingerprint, expiresAt: now.Add(ttl)}
	return true
}

func takeOpenAISSESuspect(ctx context.Context, store OpenAIWSStateStore, scope, fingerprint string) bool {
	s, _ := store.(*defaultOpenAIWSStateStore)
	if s == nil || ctx == nil || ctx.Err() != nil || !ValidOpenAISSECacheHashes([]string{scope, fingerprint}, 2) {
		return false
	}
	if cache, ok := s.cache.(OpenAISSESuspectCache); ok {
		// No read-through or fallback. Only the shared claim may allow a replay.
		cacheCtx, cancel := context.WithTimeout(ctx, openAISSECacheTimeout)
		defer cancel()
		taken, err := cache.TakeOpenAISSESuspect(cacheCtx, scope, fingerprint)
		return err == nil && taken && cacheCtx.Err() == nil
	}
	m := &s.sseSuspect
	m.mu.Lock()
	defer m.mu.Unlock()
	record, exists := m.scopes[scope]
	if !exists {
		return false
	}
	if !record.expiresAt.After(time.Now()) {
		delete(m.scopes, scope)
		return false
	}
	if record.consumed || record.fingerprint != fingerprint {
		return false
	}
	record.consumed = true
	m.scopes[scope] = record
	return true
}
