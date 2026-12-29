package interaction

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
)

var ErrDisconnected = errors.New("steering connection is closed")

// Gateway uses the same durable repository for authentication attempts and
// command decisions. Supply the underlying authenticator, without audit wrapping.
type Gateway struct {
	repository    *persistence.Repository
	policy        CurrentPolicy
	authenticator *authn.AuditedAuthenticator
}

func NewGateway(repository *persistence.Repository, policy CurrentPolicy, authenticator authn.Authenticator) (*Gateway, error) {
	if repository == nil || policy == nil {
		return nil, authz.ErrInvalid
	}
	if _, wrapped := authenticator.(*authn.AuditedAuthenticator); wrapped {
		return nil, authn.ErrUnavailable
	}
	audited, err := authn.NewAuditedAuthenticator(authenticator, repository)
	if err != nil {
		return nil, err
	}
	return &Gateway{repository: repository, policy: policy, authenticator: audited}, nil
}

func (g *Gateway) authenticate(ctx context.Context, target authz.SteeringTarget, correlation string, credential []byte) (authn.Principal, error) {
	if g == nil || g.authenticator == nil || !target.Valid() {
		return authn.Principal{}, authn.ErrUnavailable
	}
	scoped, err := authn.WithAuthenticationAttemptScope(ctx, authn.AuthenticationAttemptScope{
		IsolationDomainID: target.IsolationDomainID, CorrelationID: correlation,
	})
	if err != nil {
		return authn.Principal{}, err
	}
	principal, err := g.authenticator.Authenticate(scoped, credential)
	if err != nil {
		return authn.Principal{}, err
	}
	if !principal.AllowsIsolationDomain(target.IsolationDomainID) {
		return authn.Principal{}, authz.ErrDenied
	}
	return principal, nil
}

// A connection pins the platform identity, never the credential or its grants.
type Connection struct {
	session   *Session
	actorID   string
	actorKind authn.PrincipalKind
	id        string
	closed    *atomic.Bool
}

func (s *Session) Connect(ctx context.Context, credential []byte) (*Connection, error) {
	if s == nil || s.turn == nil {
		return nil, authz.ErrInvalid
	}
	if s.lease.stopped.Load() {
		return nil, ErrDisconnected
	}
	principal, err := s.gateway.authenticate(ctx, s.target, identity.New("cor"), credential)
	if err != nil {
		return nil, err
	}
	if s.lease.stopped.Load() {
		return nil, ErrDisconnected
	}
	if err := s.gateway.repository.CheckSteeringOwner(ctx, s.target, s.owner); err != nil {
		return nil, err
	}
	if s.lease.stopped.Load() {
		return nil, ErrDisconnected
	}
	return &Connection{session: s, actorID: principal.ID(), actorKind: principal.Kind(), id: identity.New("con"), closed: new(atomic.Bool)}, nil
}

// Close retires this controller only. A command past the effect decision
// still belongs to the turn owner and must settle its acknowledgement.
func (c *Connection) Close() {
	if c != nil && c.closed != nil {
		c.closed.Store(true)
	}
}

func (c *Connection) authenticate(ctx context.Context, correlation string, credential []byte) (authn.Principal, error) {
	if c == nil || c.session == nil || c.closed.Load() || c.session.lease.stopped.Load() {
		return authn.Principal{}, ErrDisconnected
	}
	principal, err := c.session.gateway.authenticate(ctx, c.session.target, correlation, credential)
	if err != nil {
		return authn.Principal{}, err
	}
	if principal.ID() != c.actorID || principal.Kind() != c.actorKind {
		return authn.Principal{}, authz.ErrDenied
	}
	if c.closed.Load() {
		return authn.Principal{}, ErrDisconnected
	}
	return principal, nil
}
