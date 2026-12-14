package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrAnthropicDrainShutdown        = errors.New("server shutting down during Anthropic drain")
	ErrAnthropicDrainAccountDisabled = errors.New("account disabled during Anthropic drain")
	ErrAnthropicDrainLeaseLost       = errors.New("lease lost during Anthropic drain")
	ErrAnthropicDrainCapacity        = errors.New("capacity reached for Anthropic disconnect drain")
)

// This ceiling applies even to unlimited accounts, users and keys. Never queue
// detached requests or open another connection while waiting for capacity.
var anthropicDrainCapacity = make(chan struct{}, 128)

type anthropicDrainShutdownKey struct{}

// WithAnthropicDrainShutdown carries the process stop signal separately from
// HTTP request cancellation. Connected requests retain normal graceful shutdown.
func WithAnthropicDrainShutdown(ctx, shutdown context.Context) context.Context {
	return context.WithValue(ctx, anthropicDrainShutdownKey{}, shutdown)
}

type anthropicDrainSlotsKey struct{}
type anthropicDrainSlotRefresh func(context.Context) (bool, error)

// User admission precedes account selection. Register the exact acquired
// members, but start no extra workers and change no cancellation semantics
// until Forward actually selects an eligible ordinary Anthropic stream.
type anthropicDrainSlots struct {
	interval        time.Duration
	mu              sync.Mutex
	refresh         map[string]anthropicDrainSlotRefresh
	owner           atomic.Pointer[anthropicDrainControl]
	reservationLost atomic.Bool
}

func WithAnthropicDrainSlots(ctx context.Context, ttl time.Duration) context.Context {
	if ttl <= 0 {
		ttl = 15 * time.Minute // same fallback as NewConcurrencyCache
	}
	interval := min(ttl/3, 30*time.Second)
	if interval < time.Millisecond {
		interval = time.Millisecond
	}
	return context.WithValue(ctx, anthropicDrainSlotsKey{}, &anthropicDrainSlots{
		interval: interval,
		refresh:  make(map[string]anthropicDrainSlotRefresh, 2),
	})
}

func anthropicSlots(ctx context.Context) *anthropicDrainSlots {
	if ctx == nil {
		return nil
	}
	slots, _ := ctx.Value(anthropicDrainSlotsKey{}).(*anthropicDrainSlots)
	return slots
}

func AnthropicDrainOwnsSlots(ctx context.Context) bool {
	slots := anthropicSlots(ctx)
	return slots != nil && slots.owner.Load() != nil
}

// Both the Redis and regional implementations must verify the original
// ownership. Re-running Acquire could recreate a revoked or expired member.
type drainingSlotRefresher interface {
	RefreshDrainingSlot(ctx context.Context, kind string, id int64, requestID string) (bool, error)
}

func (s *ConcurrencyService) keepRequestSlot(ctx context.Context, kind string, id int64, requestID string, renew func(context.Context) (bool, error), release func()) func() {
	slots := anthropicSlots(ctx)
	cache, ok := s.cache.(drainingSlotRefresher)
	if slots == nil || !ok {
		return keepDrainingSlot(ctx, renew, release)
	}
	slots.mu.Lock()
	slots.refresh[requestID] = func(ctx context.Context) (bool, error) {
		return cache.RefreshDrainingSlot(ctx, kind, id, requestID)
	}
	slots.mu.Unlock()
	return func() {
		slots.mu.Lock()
		delete(slots.refresh, requestID)
		slots.mu.Unlock()
		release()
	}
}

func (slots *anthropicDrainSlots) maintain(ctx context.Context, control *anthropicDrainControl) {
	slots.mu.Lock()
	refresh := make([]anthropicDrainSlotRefresh, 0, len(slots.refresh))
	for _, f := range slots.refresh {
		refresh = append(refresh, f)
	}
	slots.mu.Unlock()
	if len(refresh) == 0 {
		return
	}
	control.workers.Add(1)
	go func() {
		defer control.workers.Done()
		t := time.NewTicker(slots.interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				// A missing member or a failed ownership check must stop
				// generation before another request can use this capacity.
				check, cancel := context.WithTimeout(ctx, min(5*time.Second, slots.interval))
				for _, f := range refresh {
					if ok, err := f(check); err != nil || !ok {
						cancel()
						control.stop(ErrAnthropicDrainLeaseLost)
						return
					}
				}
				cancel()
			}
		}
	}()
}

type anthropicDrainControlKey struct{}
type anthropicDrainControl struct {
	stop         context.CancelCauseFunc
	workers      sync.WaitGroup
	mu           sync.Mutex
	started      bool
	stopShutdown func() bool
}

func (s *GatewayService) anthropicDrainUpstreamContext(ctx context.Context, accountID int64) (context.Context, context.CancelFunc) {
	base, release := detachAPIKeyUpstreamContext(ctx)
	upstream, stop := context.WithCancelCause(base)
	control := &anthropicDrainControl{stop: stop}
	upstream = context.WithValue(upstream, anthropicDrainControlKey{}, control)
	slots := anthropicSlots(ctx)
	if slots != nil {
		slots.owner.Store(control)
		if slots.reservationLost.Load() {
			stop(ErrAnthropicDrainLeaseLost)
		} else {
			slots.maintain(upstream, control)
		}
	}
	// If release-on-cancellation has already fired, never start a request
	// under a detached context with a slot that no longer belongs to us.
	if ctx.Err() != nil {
		stop(context.Cause(ctx))
	}
	return upstream, sync.OnceFunc(func() {
		stop(nil)
		release()
		control.mu.Lock()
		defer control.mu.Unlock()
		if control.stopShutdown != nil {
			control.stopShutdown()
		}
		control.workers.Wait()
		if control.started {
			<-anthropicDrainCapacity
		}
		if slots != nil {
			slots.owner.CompareAndSwap(control, nil)
		}
	})
}

type anthropicDrainAccountReader interface {
	AnthropicDrainAccountActive(context.Context, int64) (bool, error)
}

func (s *GatewayService) watchAnthropicDrainAccount(ctx context.Context, accountID int64) {
	control, _ := ctx.Value(anthropicDrainControlKey{}).(*anthropicDrainControl)
	if control == nil {
		return
	}
	control.mu.Lock()
	defer control.mu.Unlock()
	if control.started || ctx.Err() != nil {
		return
	}
	select {
	case anthropicDrainCapacity <- struct{}{}:
		control.started = true
	default:
		control.stop(ErrAnthropicDrainCapacity)
		return
	}
	if signal, ok := ctx.Value(anthropicDrainShutdownKey{}).(context.Context); ok {
		if signal.Err() != nil {
			control.stop(ErrAnthropicDrainShutdown)
			return
		}
		control.stopShutdown = context.AfterFunc(signal, func() { control.stop(ErrAnthropicDrainShutdown) })
	}
	reader, ok := s.accountRepo.(anthropicDrainAccountReader)
	if !ok {
		return
	}
	control.workers.Add(1)
	go func() {
		defer control.workers.Done()
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				check, cancel := context.WithTimeout(ctx, 2*time.Second)
				active, err := reader.AnthropicDrainAccountActive(check, accountID)
				cancel()
				if err != nil {
					control.stop(ErrAnthropicDrainLeaseLost)
					return
				}
				if !active {
					control.stop(ErrAnthropicDrainAccountDisabled)
					return
				}
			}
		}
	}()
}
