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
	if !r.reserved.CompareAndSwap(false, true) || permit.Record == nil || !time.Now().Before(permit.Deadline) {
		return nil, ErrCheckpoint
	}
	run, cancel := context.WithDeadline(ctx, permit.Deadline)
	native, err := s.session.StartTurn(run, dgruntime.StartRequest{Prompt: prompt, Model: offlineModel, WorkingDir: s.scope.WorkingDir})
	if err != nil {
		cancel()
		return nil, err
	}
	turn := &followupTurn{native: native, done: make(chan struct{})}
	go func() {
		defer cancel()
		defer close(turn.done)
		turn.result = r.observe(run, native, permit)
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

const followupCleanupTimeout = 2 * time.Second

func (r *recoveredSession) observe(run context.Context, native dgruntime.Turn, permit dgruntime.FollowupPermit) error {
	err := native.Wait(run)
	if run.Err() != nil && errors.Is(err, run.Err()) {
		// Interrupt acknowledgement alone cannot prove how the turn ended.
		stop, cancel := context.WithTimeout(context.WithoutCancel(run), followupCleanupTimeout)
		_ = native.Interrupt(stop)
		err = native.Wait(stop)
		cancel()
	}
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
		return err
	}
	record, cancel := context.WithTimeout(context.WithoutCancel(run), followupCleanupTimeout)
	defer cancel()
	if failure := permit.Record(record, status); failure != nil {
		return errors.Join(err, failure)
	}
	r.completed.Store(err == nil)
	return err
}
