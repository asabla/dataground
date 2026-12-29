package interaction

import (
	"context"
	"errors"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

type RetiredTurn struct {
	previous   *Session
	retirement *persistence.SteeringRetirement
}

// Retire waits for the owner's terminal result. The owner must drain events
// and retire this turn before starting the next one on the native session.
func (s *Session) Retire(ctx context.Context, expectedVersion int64) (*RetiredTurn, error) {
	if ctx == nil || s == nil || s.turn == nil || expectedVersion < 0 {
		return nil, authz.ErrInvalid
	}
	if s.lease.stopped.Load() {
		return nil, ErrDisconnected
	}
	err := s.turn.Wait(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var outcome string
	switch {
	case err == nil:
		outcome = "succeeded"
	case errors.Is(err, dgruntime.ErrTurnFailed):
		outcome = "failed"
	case errors.Is(err, dgruntime.ErrTurnInterrupted):
		outcome = "interrupted"
	default:
		return nil, err
	}
	if len(s.turn.Events()) != 0 {
		return nil, dgruntime.ErrTurnEventsPending
	}
	if err := s.lease.enter(ctx); err != nil {
		return nil, err
	}
	defer s.lease.leave()
	retirement, err := s.gateway.repository.RetireSteeringTurn(ctx, s.target, expectedVersion, outcome, s.owner)
	if err != nil {
		return nil, err
	}
	s.lease.retire()
	return &RetiredTurn{previous: s, retirement: retirement}, nil
}

// AttachNext preserves the session scope. Controllers must connect again.
func (r *RetiredTurn) AttachNext(ctx context.Context, turnID string, next dgruntime.Turn) (*Session, error) {
	if ctx == nil || r == nil || r.previous == nil {
		return nil, authz.ErrInvalid
	}
	successor, ok := next.(dgruntime.SteeringSuccessor)
	if !ok {
		return nil, dgruntime.ErrSteeringUnsupported
	}
	if !successor.Follows(r.previous.turn) {
		return nil, persistence.ErrSteeringConflict
	}
	gateway := r.previous.gateway
	owner := persistence.NewSteeringOwner()
	target, err := gateway.repository.ContinueSteeringTurn(ctx, r.retirement, turnID, owner, successor.SteeringBinding())
	if err != nil {
		return nil, err
	}
	return &Session{target: target, turn: successor, owner: owner, gateway: gateway, lease: newLeaseState()}, nil
}
