package codex

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/asabla/dataground/internal/authz"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

type followupStore interface {
	InvocationRecoveryBound() bool
	ReserveFollowup(context.Context, authz.FollowupTarget, string, []byte, func(context.Context) ([32]byte, error)) (dgruntime.FollowupPermit, error)
}

type recoveredSession struct {
	store     followupStore
	target    authz.CheckpointTarget
	launch    string
	reserved  atomic.Bool
	completed atomic.Bool
}

// StartFollowup binds the lifetime of the only reviewed input to ctx and
// the committed permit. Losing the start reply never releases the slot.
func (s *OfflineSession) StartFollowup(ctx context.Context, turnID, prompt string, credential []byte) (dgruntime.Turn, error) {
	r := s.recovered
	if ctx == nil || r == nil || r.reserved.Load() {
		return nil, ErrCheckpoint
	}
	target, err := authz.NewFollowupTarget(r.target, turnID, prompt)
	if err != nil {
		return nil, err
	}
	permit, err := r.store.ReserveFollowup(ctx, target, r.launch, credential, s.scope.binding)
	if err != nil {
		return nil, err
	}
	if !r.reserved.CompareAndSwap(false, true) || permit.Record == nil || permit.Renew == nil || permit.Check == nil || !time.Now().Before(permit.Deadline) {
		return nil, ErrCheckpoint
	}
	// Before the start reply there is no turn handle to interrupt. Bound
	// that gap and let the transport fail closed on a missing acknowledgement.
	start, cancel := followupDecisionContext(ctx, permit.Deadline)
	native, err := s.session.StartTurn(start, dgruntime.StartRequest{Prompt: prompt, Model: offlineModel, WorkingDir: s.scope.WorkingDir})
	cancel()
	if err != nil {
		return nil, err
	}
	turn := &followupTurn{native: native, done: make(chan struct{})}
	go func() {
		defer close(turn.done)
		turn.result = r.observe(ctx, native, permit)
	}()
	return turn, nil
}

// A caller may cancel its own wait without abandoning terminal observation.
// Keep optional native capabilities (including steering) off this handle.
type followupTurn struct {
	native dgruntime.Turn
	done   chan struct{}
	result error
}

func (t *followupTurn) Events() <-chan dgruntime.Event { return t.native.Events() }
func (t *followupTurn) ResolveApproval(context.Context, string, dgruntime.ApprovalDecision) error {
	return dgruntime.ErrApprovalNotFound
}
func (t *followupTurn) Interrupt(ctx context.Context) error { return t.native.Interrupt(ctx) }
func (t *followupTurn) Close() error                        { return t.native.Close() }
func (t *followupTurn) Wait(ctx context.Context) error {
	select {
	case <-t.done:
		return t.result
	case <-ctx.Done():
		return ctx.Err()
	}
}

const (
	followupInterval       = 5 * time.Second
	followupCleanupTimeout = 2 * time.Second
)

func followupDecisionContext(ctx context.Context, deadline time.Time) (context.Context, context.CancelFunc) {
	if limit := time.Now().Add(followupInterval); limit.Before(deadline) {
		deadline = limit
	}
	return context.WithDeadline(ctx, deadline)
}

type followupDecision struct {
	deadline time.Time
	err      error
}

// A slow dependency cannot postpone interruption beyond the old deadline.
// A late reply can never install a new deadline on a stopped turn.
func decideBefore(ctx context.Context, deadline time.Time, decide func(context.Context) (time.Time, error)) (time.Time, error) {
	bounded, cancel := followupDecisionContext(ctx, deadline)
	defer cancel()
	if err := bounded.Err(); err != nil {
		return time.Time{}, err
	}
	done := make(chan followupDecision, 1)
	go func() {
		next, err := decide(bounded)
		done <- followupDecision{next, err}
	}()
	select {
	case <-bounded.Done():
		return time.Time{}, bounded.Err()
	case result := <-done:
		if err := bounded.Err(); err != nil {
			return time.Time{}, err
		}
		limit, _ := bounded.Deadline()
		if !time.Now().Before(limit) {
			return time.Time{}, context.DeadlineExceeded
		}
		return result.deadline, result.err
	}
}

// Native Wait is repeatable and cancelling a wait does not cancel the turn.
// Keep authorization loss separate from the observed terminal status.
func superviseFollowup(ctx context.Context, native dgruntime.Turn, permit dgruntime.FollowupPermit) (terminal, loss error) {
	deadline := permit.Deadline
	for {
		now := time.Now()
		remaining := deadline.Sub(now)
		if remaining <= 0 {
			return interruptFollowup(ctx, native), context.DeadlineExceeded
		}
		// Bound the frequency near a fixed grant or checkpoint expiry.
		delay := min(remaining, followupInterval, max(remaining/2, 250*time.Millisecond))
		wait, cancel := context.WithDeadline(ctx, now.Add(delay))
		err := native.Wait(wait)
		elapsed := wait.Err() != nil && errors.Is(err, wait.Err())
		cancel()
		if err == nil {
			_, failure := decideBefore(ctx, deadline, func(check context.Context) (time.Time, error) {
				return deadline, permit.Check(check)
			})
			return nil, failure
		}
		if !elapsed {
			return err, nil
		}
		next, err := decideBefore(ctx, deadline, permit.Renew)
		if err != nil {
			return interruptFollowup(ctx, native), err
		}
		deadline = next
	}
}

func interruptFollowup(ctx context.Context, native dgruntime.Turn) error {
	// Interrupt acknowledgement alone cannot prove how the turn ended.
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), followupCleanupTimeout)
	defer cancel()
	_ = native.Interrupt(stop)
	return native.Wait(stop)
}

func (r *recoveredSession) observe(run context.Context, native dgruntime.Turn, permit dgruntime.FollowupPermit) error {
	err, loss := superviseFollowup(run, native, permit)
	var status string
	switch {
	case err == nil:
		status = "completed"
	case errors.Is(err, dgruntime.ErrTurnInterrupted):
		status = "interrupted"
	case errors.Is(err, dgruntime.ErrTurnFailed):
		status = "failed"
	default:
		_ = native.Close()
		return errors.Join(err, loss)
	}
	record, cancel := context.WithTimeout(context.WithoutCancel(run), followupCleanupTimeout)
	defer cancel()
	if failure := permit.Record(record, status); failure != nil {
		return errors.Join(err, loss, failure)
	}
	if loss != nil {
		return errors.Join(err, loss)
	}
	if err == nil && run.Err() != nil {
		return run.Err()
	}
	r.completed.Store(err == nil)
	return err
}
