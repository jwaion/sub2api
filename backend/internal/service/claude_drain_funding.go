package service

import (
	"context"
	"sync"
	"sync/atomic"
)

// Keep the same owner across account switches and the asynchronous usage
// callback. Before dispatch it must be invisible to other billing paths.
type deferredClaudeLease struct {
	lease  *TeamRequest
	once   sync.Once
	err    error
	active atomic.Bool
}

func (p *deferredClaudeLease) release() {
	if p.active.Load() {
		p.lease.releaseOwner()
	}
}

// BindPersonalSubscription is only for a pinned subscription with no wallet
// fallback. Existing team admissions still need a zero ceiling.
func BindPersonalSubscription(ctx context.Context, userID int64) (context.Context, error) {
	if pending, ok := ctx.Value(teamRequestContextKey{}).(*deferredClaudeLease); ok {
		if pending.lease.userID != userID || pending.active.Load() {
			return ctx, ErrBillingServiceUnavailable
		}
		return context.WithValue(ctx, teamRequestContextKey{}, (*TeamRequest)(nil)), nil
	}
	l := TeamRequestFromContext(ctx)
	if !l.Personal() {
		return ctx, nil
	}
	if err := l.ReservePersonalCharge(ctx, userID, 0); err != nil {
		return ctx, err
	}
	l.subscriptionOnly.Store(true)
	return ctx, nil
}

// ProtectClaudeStream runs after account selection and before the first POST.
// For a nonmember, create the row and mark it pending in one transaction.
func ProtectClaudeStream(ctx context.Context) error {
	if pending, ok := ctx.Value(teamRequestContextKey{}).(*deferredClaudeLease); ok {
		pending.once.Do(func() {
			l := pending.lease
			acquired, err := l.repo.BeginPersonalTransferLease(ctx, l.userID, l.id, l.origin)
			if err != nil {
				pending.err = err
				return
			}
			if !acquired {
				pending.err = ErrBillingServiceUnavailable
				return
			}
			pending.active.Store(true)
		})
		return pending.err
	}
	if l := TeamRequestFromContext(ctx); l.Personal() {
		return l.repo.ProtectClaudeDrain(ctx, l.userID, l.id)
	}
	return nil
}

// HoldClaudeDrain leaves unresolved wallet usage for reconciliation.
func (t *TeamRequest) HoldClaudeDrain() {
	if t.Personal() && !t.subscriptionOnly.Load() {
		t.Hold()
	}
}
