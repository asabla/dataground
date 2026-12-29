// Package interaction mediates internal commands against an owner-bound turn.
// It does not own runtime startup or public transport.
package interaction

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

// CurrentPolicy must resolve the current trusted snapshot on each call.
// Return nil when it is unavailable or has been withdrawn.
type CurrentPolicy func(context.Context, authz.SteeringTarget) *authz.SteeringPolicy

type Session struct {
	target  authz.SteeringTarget
	turn    dgruntime.BoundSteeringTurn
	owner   persistence.SteeringOwner
	gateway *Gateway
	lease   *leaseState
}

// Bind requires the owner to supply the exact platform target and live turn.
// Only the initial binding goes through Bind. Successors require retirement.
func (g *Gateway) Bind(ctx context.Context, target authz.SteeringTarget, turn dgruntime.Turn, owner persistence.SteeringOwner) (*Session, error) {
	if ctx == nil || g == nil || g.repository == nil || g.policy == nil || !target.Valid() {
		return nil, authz.ErrInvalid
	}
	active, ok := turn.(dgruntime.BoundSteeringTurn)
	if !ok {
		return nil, dgruntime.ErrSteeringUnsupported
	}
	if err := g.repository.BindSteeringTurn(ctx, target, owner, active.SteeringBinding()); err != nil {
		return nil, err
	}
	return &Session{target: target, turn: active, owner: owner, gateway: g, lease: newLeaseState()}, nil
}

// Heartbeat must be driven by the worker, independently of controller traffic.
func (s *Session) Heartbeat(ctx context.Context) (time.Time, error) {
	if ctx == nil || s == nil || s.turn == nil {
		return time.Time{}, authz.ErrInvalid
	}
	if err := s.lease.enter(ctx); err != nil {
		return time.Time{}, err
	}
	defer s.lease.leave()
	return s.gateway.repository.RenewSteeringOwner(ctx, s.target, s.owner)
}

type Command struct {
	ID              string
	ClientSequence  int64
	ExpectedVersion int64
	Text            string
}

// Recover looks up a command after disconnection or process loss. It requires
// current entry authority but has no native handle and cannot reserve work.
func (g *Gateway) Recover(ctx context.Context, target authz.SteeringTarget, credential []byte, command Command) (persistence.SteeringReceipt, error) {
	correlation := identity.New("cor")
	principal, err := g.authenticate(ctx, target, correlation, credential)
	if err != nil {
		return persistence.SteeringReceipt{}, err
	}
	history := &Session{target: target, gateway: g}
	receipt, _, err := history.admit(ctx, principal, identity.New("con"), correlation, command)
	return receipt, err
}

func (s *Session) admit(ctx context.Context, principal authn.Principal, connectionID, correlation string, command Command) (persistence.SteeringReceipt, *persistence.SteeringReservation, error) {
	if err := dgruntime.ValidateSteeringText(command.Text); err != nil {
		return persistence.SteeringReceipt{}, nil, err
	}
	request := authz.SteeringRequest{
		Target: s.target, ConnectionID: connectionID, CommandID: command.ID, CorrelationID: correlation,
		ExpectedVersion: command.ExpectedVersion, ClientSequence: command.ClientSequence,
	}
	policy := s.gateway.policy(ctx, s.target)
	if s.lease != nil && s.lease.stopped.Load() {
		return persistence.SteeringReceipt{}, nil, ErrDisconnected
	}
	entry, err := policy.Decide(ctx, principal, request, authz.SteeringEntry)
	if err != nil {
		return persistence.SteeringReceipt{}, nil, err
	}
	digest := sha256.Sum256([]byte(command.Text))
	return s.gateway.repository.AdmitSteering(ctx, entry, digest, s.owner)
}

func (c *Connection) Steer(ctx context.Context, credential []byte, command Command) (persistence.SteeringReceipt, error) {
	correlation := identity.New("cor")
	principal, err := c.authenticate(ctx, correlation, credential)
	if err != nil {
		return persistence.SteeringReceipt{}, err
	}
	session := c.session
	receipt, reservation, err := session.admit(ctx, principal, c.id, correlation, command)
	if err != nil || reservation == nil {
		return receipt, err
	}

	// Never infer effect permission from entry. Admission can outlive a policy
	// change and only the original controller can supply the second decision.
	delivery, err := session.gateway.repository.AuthorizeSteeringEffect(ctx, reservation, func(ctx context.Context) (authz.SteeringDecision, error) {
		policy := session.gateway.policy(ctx, session.target)
		// Record a withheld effect if the controller disconnected during
		// admission. Leaving a bare reservation would block everyone else.
		if c.closed.Load() || session.lease.stopped.Load() {
			policy = nil
		}
		return policy.Decide(ctx, principal, receipt.Request, authz.SteeringEffect)
	})
	if err != nil {
		if errors.Is(err, authz.ErrDenied) || errors.Is(err, authz.ErrUnavailable) {
			receipt.Status = persistence.SteeringWithheld
		}
		return receipt, err
	}
	// Permission is already recorded. Losing the lease here must leave
	// the receipt ambiguous, just like losing the worker during delivery.
	if err := session.gateway.repository.CheckSteeringOwner(ctx, session.target, session.owner); err != nil || session.lease.stopped.Load() {
		return receipt, persistence.ErrSteeringUnknown
	}
	if err := session.turn.Steer(ctx, command.Text); err != nil {
		return receipt, persistence.ErrSteeringUnknown
	}
	// Once the native side has acknowledged, a disconnected caller should
	// not prevent the owner from recording the result.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := session.gateway.repository.AcknowledgeSteering(recordCtx, delivery); err != nil {
		return receipt, persistence.ErrSteeringUnknown
	}
	receipt.Status = persistence.SteeringAcknowledged
	return receipt, nil
}
