// Package interaction mediates internal commands against an owner-bound turn.
// It does not own runtime startup, authentication or public transport.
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
	target     authz.SteeringTarget
	turn       dgruntime.SteeringTurn
	repository *persistence.Repository
	policy     CurrentPolicy
}

// Bind requires the owner to supply the exact platform target and live turn.
// A platform session can be bound only once, including across process restarts.
func Bind(ctx context.Context, repository *persistence.Repository, policy CurrentPolicy, target authz.SteeringTarget, turn dgruntime.Turn) (*Session, error) {
	if ctx == nil || repository == nil || policy == nil || !target.Valid() {
		return nil, authz.ErrInvalid
	}
	active, ok := turn.(dgruntime.SteeringTurn)
	if !ok {
		return nil, dgruntime.ErrSteeringUnsupported
	}
	if err := repository.BindSteeringTurn(ctx, target); err != nil {
		return nil, err
	}
	return &Session{target: target, turn: active, repository: repository, policy: policy}, nil
}

type Connection struct {
	session   *Session
	principal authn.Principal
	id        string
}

// Connect receives the principal from the authentication boundary. A
// reconnect gets its own client sequence and cannot inherit another actor.
func (s *Session) Connect(principal authn.Principal) (*Connection, error) {
	if s == nil || s.repository == nil || s.policy == nil || !s.target.Valid() || !principal.Valid() || !principal.AllowsIsolationDomain(s.target.IsolationDomainID) {
		return nil, authz.ErrDenied
	}
	return &Connection{session: s, principal: principal, id: identity.New("con")}, nil
}

type Command struct {
	ID              string
	ClientSequence  int64
	ExpectedVersion int64
	Text            string
}

// Recover looks up a command after disconnection or process loss. It requires
// current entry authority but has no native handle and cannot reserve work.
func Recover(ctx context.Context, repository *persistence.Repository, policy CurrentPolicy, target authz.SteeringTarget, principal authn.Principal, command Command) (persistence.SteeringReceipt, error) {
	history := &Session{target: target, repository: repository, policy: policy}
	connection, err := history.Connect(principal)
	if err != nil {
		return persistence.SteeringReceipt{}, err
	}
	receipt, _, err := connection.admit(ctx, command, true)
	return receipt, err
}

func (c *Connection) decide(ctx context.Context, request authz.SteeringRequest, phase authz.SteeringPhase) (authz.SteeringDecision, error) {
	policy := c.session.policy(ctx, c.session.target)
	return policy.Decide(ctx, c.principal, request, phase)
}

func (c *Connection) admit(ctx context.Context, command Command, readOnly bool) (persistence.SteeringReceipt, *persistence.SteeringReservation, error) {
	if c == nil || c.session == nil || ctx == nil {
		return persistence.SteeringReceipt{}, nil, authz.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return persistence.SteeringReceipt{}, nil, err
	}
	if err := dgruntime.ValidateSteeringText(command.Text); err != nil {
		return persistence.SteeringReceipt{}, nil, err
	}
	session := c.session
	request := authz.SteeringRequest{
		Target: session.target, ConnectionID: c.id, CommandID: command.ID, CorrelationID: identity.New("cor"),
		ExpectedVersion: command.ExpectedVersion, ClientSequence: command.ClientSequence,
	}
	entry, err := c.decide(ctx, request, authz.SteeringEntry)
	if err != nil {
		return persistence.SteeringReceipt{}, nil, err
	}
	digest := sha256.Sum256([]byte(command.Text))
	return session.repository.AdmitSteering(ctx, entry, digest, readOnly)
}

func (c *Connection) Steer(ctx context.Context, command Command) (persistence.SteeringReceipt, error) {
	receipt, reservation, err := c.admit(ctx, command, false)
	if err != nil || reservation == nil {
		return receipt, err
	}

	session := c.session
	// Never infer effect permission from entry. Admission can outlive a policy
	// change and only the original controller can supply the second decision.
	delivery, err := session.repository.AuthorizeSteeringEffect(ctx, reservation, func(ctx context.Context) (authz.SteeringDecision, error) {
		return c.decide(ctx, receipt.Request, authz.SteeringEffect)
	})
	if err != nil {
		if errors.Is(err, authz.ErrDenied) || errors.Is(err, authz.ErrUnavailable) {
			receipt.Status = persistence.SteeringWithheld
		}
		return receipt, err
	}
	if err := session.turn.Steer(ctx, command.Text); err != nil {
		return receipt, persistence.ErrSteeringUnknown
	}
	// Once the native side has acknowledged, a disconnected caller should
	// not prevent the owner from recording the result.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := session.repository.AcknowledgeSteering(recordCtx, delivery); err != nil {
		return receipt, persistence.ErrSteeringUnknown
	}
	receipt.Status = persistence.SteeringAcknowledged
	return receipt, nil
}
