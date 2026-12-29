package persistence_test

import (
	"context"
	"errors"
	"testing"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/interaction"
	"github.com/asabla/dataground/internal/persistence"
)

func TestSteeringAuthenticatesEveryCommandAndReceiptLookup(t *testing.T) {
	f := newSteeringFixture(t)
	controller := f.bind(t, `permit(principal,action,resource);`)
	f.accounts["other"] = steeringPrincipal(t, f.target.IsolationDomainID)
	f.accounts["foreign"] = steeringPrincipal(t, identity.New("iso"))
	service, err := authn.NewPrincipal(authn.PrincipalInput{
		ID: f.actor.ID(), Kind: authn.PrincipalService, Issuer: "test", Subject: "service", Audience: authn.APIAudience,
		IsolationDomains: []string{f.target.IsolationDomainID},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.accounts["service"] = service
	cmd := steeringCommand(1, 0)
	delete(f.accounts, "first")
	for token, want := range map[string]error{"other": authz.ErrDenied, "foreign": authz.ErrDenied, "service": authz.ErrDenied, "first": authn.ErrInvalidCredential} {
		if _, err := controller.Steer(f.ctx, []byte(token), cmd); !errors.Is(err, want) {
			t.Fatal("authentication or scope check failed", err)
		}
	}
	if f.turn.calls.Load() != 0 {
		t.Fatal("invalid credentials reached turn")
	}
	f.accounts["renewed"] = f.actor
	receipt, err := controller.Steer(f.ctx, []byte("renewed"), cmd)
	if err != nil || receipt.Status != persistence.SteeringAcknowledged {
		t.Fatal("credential rotation changed principal", err)
	}
	var correlated int
	if err := f.pool.QueryRow(f.ctx, `
		SELECT count(*) FROM authentication_attempts a
		JOIN session_steering_decisions d USING (isolation_domain_id,correlation_id)
		WHERE a.isolation_domain_id=$1 AND a.correlation_id=$2 AND a.outcome='authenticated'
		AND a.principal_id=d.actor_id AND a.principal_kind=d.actor_kind AND d.connection_id=$3`,
		f.target.IsolationDomainID, receipt.Request.CorrelationID, receipt.Request.ConnectionID).Scan(&correlated); err != nil || correlated != 2 {
		t.Fatal("authentication could not be linked to both decisions", err)
	}
	delete(f.accounts, "renewed")
	if _, err := controller.Steer(f.ctx, []byte("renewed"), cmd); !errors.Is(err, authn.ErrInvalidCredential) {
		t.Fatal("revoked credential replayed receipt", err)
	}
	if _, err := f.gateway(t, f.repo).Recover(f.ctx, f.target, []byte("renewed"), cmd); !errors.Is(err, authn.ErrInvalidCredential) {
		t.Fatal("revoked credential recovered receipt", err)
	}
	if f.turn.calls.Load() != 1 {
		t.Fatal("authentication failure repeated input")
	}
}

func TestSteeringDisconnectWithholdsPendingInputAndPreservesPeers(t *testing.T) {
	f := newSteeringFixture(t)
	controller := f.bind(t, `permit(principal,action,resource);`)
	f.accounts["peer"] = steeringPrincipal(t, f.target.IsolationDomainID)
	peer, err := f.session.Connect(f.ctx, []byte("peer"))
	if err != nil {
		t.Fatal(err)
	}
	source := f.policy
	calls := 0
	f.policy = func(ctx context.Context, target authz.SteeringTarget) *authz.SteeringPolicy {
		calls++
		if calls == 2 {
			controller.Close()
		}
		return source(ctx, target)
	}
	receipt, err := controller.Steer(f.ctx, []byte("first"), steeringCommand(1, 0))
	if !errors.Is(err, authz.ErrUnavailable) || receipt.Status != persistence.SteeringWithheld || f.turn.calls.Load() != 0 {
		t.Fatal("disconnect before effect did not withhold command", err)
	}
	controller.Close()
	if _, err := controller.Steer(f.ctx, []byte("first"), steeringCommand(2, 1)); !errors.Is(err, interaction.ErrDisconnected) {
		t.Fatal("disconnected controller retained authority", err)
	}
	f.turn.send = func(context.Context, string) error { peer.Close(); return nil }
	next, err := peer.Steer(f.ctx, []byte("peer"), steeringCommand(1, 1))
	if err != nil || next.Status != persistence.SteeringAcknowledged || f.turn.calls.Load() != 1 {
		t.Fatal("lost in-flight peer command", err)
	}
}

func TestSteeringAuthenticationAuditFailureBlocksAdmission(t *testing.T) {
	f := newSteeringFixture(t)
	controller := f.bind(t, `permit(principal,action,resource);`)
	if _, err := f.pool.Exec(f.ctx, `ALTER TABLE authentication_attempts ADD CONSTRAINT reject_new_attempt CHECK (false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Steer(f.ctx, []byte("first"), steeringCommand(1, 0)); !errors.Is(err, authn.ErrUnavailable) {
		t.Fatal("audit unavailable", err)
	}
	var count int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM session_steering_decisions`).Scan(&count); err != nil || count != 0 || f.turn.calls.Load() != 0 {
		t.Fatal("unaudited command admitted", err)
	}
}
