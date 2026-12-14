//go:build unit

package service

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type anthropicDrainSlotCache struct {
	apiKeyAdmissionLifecycleCache
	lost    string
	renewed map[string]string
}

func (c *anthropicDrainSlotCache) RefreshDrainingSlot(_ context.Context, kind string, _ int64, requestID string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.renewed[kind] = requestID
	return kind != c.lost, nil
}

type anthropicDrainAccounts struct {
	AccountRepository
	disabled atomic.Bool
}

func (r *anthropicDrainAccounts) AnthropicDrainAccountActive(context.Context, int64) (bool, error) {
	return !r.disabled.Load(), nil
}

func TestAnthropicDrainResourceOwnership(t *testing.T) {
	for _, loss := range []string{"account", "user", "api_key", "balance", "disabled", "shutdown", "none"} {
		t.Run(loss, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, disconnect := context.WithCancel(t.Context())
				defer disconnect()
				shutdown, stop := context.WithCancel(t.Context())
				defer stop()
				ctx, done := WithAPIKeyAdmissionOwner(WithAnthropicDrainShutdown(client, shutdown))
				defer done()
				ctx = WithAnthropicDrainSlots(ctx, 6*time.Second)
				cache := &anthropicDrainSlotCache{renewed: make(map[string]string)}
				cache.acquireResult = true
				admission := NewConcurrencyService(cache)
				key, err := admission.AcquireAPIKeySlot(ctx, 7, 1)
				require.NoError(t, err)
				defer key.ReleaseFunc()
				user, err := admission.AcquireUserSlot(ctx, 8, 1)
				require.NoError(t, err)
				defer user.ReleaseFunc()
				account, err := admission.AcquireAccountSlot(ctx, 9, 1)
				require.NoError(t, err)
				defer account.ReleaseFunc()
				balance := newMemInflightCache(1)
				res, err := newInflightSvc(t, balance, 3).ReserveInflight(ctx, &User{ID: 8}, nil, nil, 0.9)
				require.NoError(t, err)
				require.NotNil(t, res)
				defer res.HandlerDone()
				require.False(t, AnthropicDrainOwnsSlots(ctx))
				accounts := &anthropicDrainAccounts{}
				gateway := &GatewayService{accountRepo: accounts}
				d := gateway.newAnthropicDrain(ctx, client, 9, 180*time.Second)
				defer d.close()
				require.True(t, AnthropicDrainOwnsSlots(ctx))
				disconnect()
				time.Sleep(12 * time.Second)
				synctest.Wait()
				require.NoError(t, d.upstream.Err())
				cache.mu.Lock()
				accountRef, userRef, keyRef := cache.renewed["account"], cache.renewed["user"], cache.id
				keyReleases := len(cache.releases)
				cache.mu.Unlock()
				require.Equal(t, account.RequestID, accountRef)
				require.Equal(t, user.RequestID, userRef)
				require.NotEmpty(t, keyRef)
				require.Zero(t, keyReleases)
				require.Empty(t, cache.releasedAccountIDs)
				require.Equal(t, 1, balance.count())
				require.Positive(t, balance.renews.Load())

				expected := ErrAnthropicDrainLeaseLost
				switch loss {
				case "api_key":
					cache.mu.Lock()
					cache.id = ""
					cache.mu.Unlock()
					expected = ErrAPIKeySlotLeaseLost
				case "balance":
					balance.mu.Lock()
					delete(balance.res, res.requestID)
					balance.mu.Unlock()
				case "disabled":
					accounts.disabled.Store(true)
					expected = ErrAnthropicDrainAccountDisabled
				case "shutdown":
					stop()
					expected = ErrAnthropicDrainShutdown
				default:
					cache.mu.Lock()
					cache.lost = loss
					cache.mu.Unlock()
				}
				time.Sleep(6 * time.Second)
				synctest.Wait()
				if loss != "none" {
					require.ErrorIs(t, context.Cause(d.upstream), expected)
				} else {
					require.NoError(t, d.upstream.Err())
				}
				d.close()
				require.False(t, AnthropicDrainOwnsSlots(ctx))
				taskDone := res.Acquire()
				res.HandlerDone()
				if loss != "balance" {
					require.Equal(t, 1, balance.count())
				}
				taskDone()
				require.Equal(t, 0, balance.count())
				require.Equal(t, int32(1), balance.releaseCt.Load())
			})
		})
	}
}

func TestAnthropicDrainResourceCapacity(t *testing.T) {
	svc := &GatewayService{}
	ctx := t.Context()
	drains := make([]*anthropicDrain, cap(anthropicDrainCapacity))
	var group sync.WaitGroup
	for i := range drains {
		d := svc.newAnthropicDrain(ctx, ctx, 1, 180*time.Second)
		drains[i] = d
		defer d.close()
		group.Go(func() { d.begin("write_failed") })
	}
	group.Wait()
	for _, d := range drains {
		require.NoError(t, d.upstream.Err())
	}
	last := svc.newAnthropicDrain(ctx, ctx, 1, 180*time.Second)
	defer last.close()
	require.NoError(t, last.upstream.Err(), "live client does not consume drain capacity")
	last.begin("client_context")
	require.ErrorIs(t, context.Cause(last.upstream), ErrAnthropicDrainCapacity)
	for _, d := range drains {
		group.Go(d.close)
	}
	group.Wait()
	require.Empty(t, anthropicDrainCapacity)
}

func TestAnthropicDrainResourceNoAttemptAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(WithAnthropicDrainSlots(t.Context(), time.Minute))
	cancel()
	svc := &GatewayService{}
	upstream, release := svc.anthropicDrainUpstreamContext(ctx, 1)
	defer release()
	require.ErrorIs(t, upstream.Err(), context.Canceled)
}
