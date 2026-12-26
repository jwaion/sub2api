package service

import (
	"context"
	"sync"
	"time"
)

// OpenAISSERecoveryCache is optional on GatewayCache. The keys and members are
// opaque SHA-256 digests. A read must retain each member's original expiry.
type OpenAISSERecoveryCache interface {
	MarkOpenAISSERejectedDigests(ctx context.Context, scopes, digests []string, ttl time.Duration) error
	GetOpenAISSERejectedDigests(ctx context.Context, scopes []string) (map[string]map[string]time.Time, error)
}

const (
	OpenAISSEMaxDigestsPerScope = 128
	openAISSEMaxLocalScopes     = 4096
	openAISSECacheTimeout       = 50 * time.Millisecond
)

func ValidOpenAISSECacheHashes(values []string, limit int) bool {
	if len(values) == 0 || len(values) > limit {
		return false
	}
	for _, v := range values {
		if len(v) != 64 {
			return false
		}
		for i := range len(v) {
			if c := v[i]; c >= '0' && c <= '9' || c >= 'a' && c <= 'f' {
				continue
			}
			return false
		}
	}
	return true
}

// Keep SSE observations separate from WS/HTTP 400 lineage. A digest known on
// one route must not be stripped by a path with different replay safeguards.
type openAISSERejectionMemory struct {
	mu     sync.Mutex
	scopes map[string]map[string]time.Time
}

func (m *openAISSERejectionMemory) prune(scope string, now time.Time) {
	entries := m.scopes[scope]
	for digest, expiry := range entries {
		if !expiry.After(now) {
			delete(entries, digest)
		}
	}
	if len(entries) == 0 {
		delete(m.scopes, scope)
	}
}

func (m *openAISSERejectionMemory) cleanup(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	remaining := openAIWSStateStoreCleanupMaxPerMap
	for scope := range m.scopes {
		m.prune(scope, now)
		remaining--
		if remaining == 0 {
			return
		}
	}
}

// Caller holds mu. Both local writes and shared reads are additive so a
// concurrent cache read never erases a rejection seen during a Redis outage.
func (m *openAISSERejectionMemory) merge(scope string, updates map[string]time.Time, now time.Time) {
	m.prune(scope, now)
	if len(updates) == 0 {
		return
	}
	if m.scopes == nil {
		m.scopes = make(map[string]map[string]time.Time)
	}
	ensureBindingCapacity(m.scopes, scope, openAISSEMaxLocalScopes)
	if m.scopes[scope] == nil {
		m.scopes[scope] = make(map[string]time.Time)
	}
	entries := m.scopes[scope]
	for digest, expiry := range updates {
		if !expiry.After(now) {
			continue
		}
		ensureBindingCapacity(entries, digest, OpenAISSEMaxDigestsPerScope)
		entries[digest] = expiry
	}
}

// Report a successful local write even if the best-effort Redis mirror fails.
func markOpenAISSERejectedDigests(ctx context.Context, store OpenAIWSStateStore, scopes, digests []string, ttl time.Duration) bool {
	s, _ := store.(*defaultOpenAIWSStateStore)
	if s == nil || !ValidOpenAISSECacheHashes(scopes, 2) || !ValidOpenAISSECacheHashes(digests, OpenAISSEMaxDigestsPerScope) ||
		ttl < time.Millisecond || ttl > MaxOpenAISSERecoveryTTLHours*time.Hour {
		return false
	}
	s.maybeCleanup()
	now := time.Now()
	updates := make(map[string]time.Time, len(digests))
	for _, digest := range digests {
		updates[digest] = now.Add(ttl)
	}
	s.sseRejected.mu.Lock()
	for _, scope := range scopes {
		s.sseRejected.merge(scope, updates, now)
	}
	s.sseRejected.mu.Unlock()
	if cache, ok := s.cache.(OpenAISSERecoveryCache); ok {
		// A canceled stream may be followed immediately by a reconnect.
		cacheCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openAISSECacheTimeout)
		defer cancel()
		_ = cache.MarkOpenAISSERejectedDigests(cacheCtx, scopes, digests, ttl)
	}
	return true
}

func getOpenAISSERejectedDigests(ctx context.Context, store OpenAIWSStateStore, scopes []string) map[string]struct{} {
	s, _ := store.(*defaultOpenAIWSStateStore)
	if s == nil || !ValidOpenAISSECacheHashes(scopes, 2) {
		return nil
	}
	s.maybeCleanup()
	// Always check the shared cache on eligible requests. Another node may
	// have learned a different invalid item even when this node has a hit.
	var shared map[string]map[string]time.Time
	if cache, ok := s.cache.(OpenAISSERecoveryCache); ok {
		cacheCtx, cancel := context.WithTimeout(ctx, openAISSECacheTimeout)
		defer cancel()
		if records, err := cache.GetOpenAISSERejectedDigests(cacheCtx, scopes); err == nil {
			shared = records
		}
	}
	s.sseRejected.mu.Lock()
	defer s.sseRejected.mu.Unlock()
	now := time.Now()
	var result map[string]struct{}
	for _, scope := range scopes {
		s.sseRejected.merge(scope, shared[scope], now)
		for digest := range s.sseRejected.scopes[scope] {
			if result == nil {
				result = make(map[string]struct{})
			}
			result[digest] = struct{}{}
		}
	}
	return result
}
