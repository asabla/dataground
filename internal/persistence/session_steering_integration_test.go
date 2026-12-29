package persistence_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/interaction"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

type syntheticSteeringTurn struct {
	dgruntime.Turn
	binding  [32]byte
	previous dgruntime.SteeringTurn
	events   chan dgruntime.Event
	terminal error
	calls    atomic.Int32
	send     func(context.Context, string) error
}

func (turn *syntheticSteeringTurn) SteeringBinding() [32]byte { return turn.binding }

func (turn *syntheticSteeringTurn) Steer(ctx context.Context, text string) error {
	turn.calls.Add(1)
	if turn.send != nil {
		return turn.send(ctx, text)
	}
	return nil
}

// Only credential validation and native input are simulated. The gateway
// still has to record each authentication attempt before policy evaluation.
type steeringAccounts map[string]authn.Principal

func (steeringAccounts) AuthenticationMethod() authn.AuthenticationMethod {
	return authn.AuthenticationMethodOIDC
}
func (a steeringAccounts) Authenticate(_ context.Context, token []byte) (authn.Principal, error) {
	p, ok := a[string(token)]
	if !ok {
		return authn.Principal{}, authn.ErrInvalidCredential
	}
	return p, nil
}

type steeringFixture struct {
	owner    persistence.SteeringOwner
	accounts steeringAccounts
	ctx      context.Context
	pool     *pgxpool.Pool
	target   authz.SteeringTarget
	actor    authn.Principal
	repo     *persistence.Repository
	turn     *syntheticSteeringTurn
	session  *interaction.Session
	policy   interaction.CurrentPolicy
}

func steeringPrincipal(t *testing.T, scope string) authn.Principal {
	t.Helper()
	id := identity.New("usr")
	principal, err := authn.NewPrincipal(authn.PrincipalInput{ID: id, Kind: authn.PrincipalHuman, Issuer: "test", Subject: id, Audience: authn.APIAudience, IsolationDomains: []string{scope}})
	if err != nil {
		t.Fatal(err)
	}
	return principal
}

func newSteeringFixture(t *testing.T) *steeringFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	pool := resetOperatorAuditDatabase(t, ctx)
	t.Cleanup(pool.Close)
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "TRUNCATE session_steering_targets CASCADE"); err != nil {
			t.Error(err)
		}
	})
	scope := identity.New("iso")
	target := authz.SteeringTarget{IsolationDomainID: scope, ServiceID: identity.New("svc"), RevisionID: identity.New("rev"), SessionID: identity.New("ses"), TurnID: identity.New("trn")}
	actor := steeringPrincipal(t, scope)
	repo := persistence.NewRepository(pool)
	if _, err := repo.CreateService(ctx, testIdempotency(scope, "service"), persistence.CreateServiceInput{ID: target.ServiceID, Name: "steering fixture", ActorID: actor.ID(), CorrelationID: identity.New("cor")}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateRevision(ctx, testIdempotency(scope, "revision"), persistence.CreateRevisionInput{ID: target.RevisionID, ServiceID: target.ServiceID, RuntimeProfile: "reference/v1", ActorID: actor.ID(), CorrelationID: identity.New("cor")}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE service_revisions SET state='published' WHERE isolation_domain_id=$1 AND id=$2`, scope, target.RevisionID); err != nil {
		t.Fatal(err)
	}
	return &steeringFixture{accounts: steeringAccounts{"first": actor}, ctx: ctx, pool: pool, repo: repo, target: target, actor: actor, owner: persistence.NewSteeringOwner(), turn: &syntheticSteeringTurn{binding: sha256.Sum256([]byte(target.TurnID))}}
}

func (f *steeringFixture) gateway(t *testing.T, repo *persistence.Repository) *interaction.Gateway {
	t.Helper()
	gateway, err := interaction.NewGateway(repo, func(ctx context.Context, target authz.SteeringTarget) *authz.SteeringPolicy {
		return f.policy(ctx, target)
	}, f.accounts)
	if err != nil {
		t.Fatal(err)
	}
	return gateway
}

func (f *steeringFixture) bind(t *testing.T, source string) *interaction.Connection {
	t.Helper()
	policy, err := authz.NewSteeringPolicy(f.target, "controllers", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	f.policy = func(context.Context, authz.SteeringTarget) *authz.SteeringPolicy { return policy }
	f.session, err = f.gateway(t, f.repo).Bind(f.ctx, f.target, f.turn, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := f.session.Connect(f.ctx, []byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func steeringCommand(sequence, version int64) interaction.Command {
	return interaction.Command{ID: identity.New("cmd"), ClientSequence: sequence, ExpectedVersion: version, Text: "private synthetic instruction"}
}

func TestSteeringReceiptsSurviveReconnectWithoutReissuingInput(t *testing.T) {
	f := newSteeringFixture(t)
	controller := f.bind(t, `permit(principal,action,resource);`)
	command := steeringCommand(1, 0)
	f.turn.send = func(_ context.Context, text string) error {
		if text != command.Text {
			t.Fatal("steering text changed")
		}
		var decisions int
		if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM session_steering_decisions WHERE command_id=$1 AND outcome='allowed' AND server_sequence=1`, command.ID).Scan(&decisions); err != nil || decisions != 2 {
			t.Fatal("delivery preceded committed decisions", err)
		}
		return nil
	}
	receipt, err := controller.Steer(f.ctx, []byte("first"), command)
	if err != nil || receipt.Status != persistence.SteeringAcknowledged || receipt.ActorID != f.actor.ID() || receipt.ServerSequence != 1 || receipt.Request.Target != f.target {
		t.Fatal("incorrect receipt", err)
	}
	restarted := f.gateway(t, persistence.NewRepository(f.pool))
	if _, err := restarted.Bind(f.ctx, f.target, &syntheticSteeringTurn{}, persistence.NewSteeringOwner()); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("session rebound after restart", err)
	}
	replayed, err := restarted.Recover(f.ctx, f.target, []byte("first"), command)
	if err != nil || replayed != receipt {
		t.Fatal("receipt changed across restart", err)
	}
	f.accounts["other"] = steeringPrincipal(t, f.target.IsolationDomainID)
	if _, err := restarted.Recover(f.ctx, f.target, []byte("other"), command); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("controller read a different actor's receipt", err)
	}
	f.accounts["foreign"] = steeringPrincipal(t, identity.New("iso"))
	if _, err := f.session.Connect(f.ctx, []byte("foreign")); !errors.Is(err, authz.ErrDenied) {
		t.Fatal("foreign principal admitted")
	}
	if _, err := restarted.Recover(f.ctx, f.target, []byte("first"), steeringCommand(2, 1)); !errors.Is(err, persistence.ErrSteeringMissing) {
		t.Fatal("recovery created new command", err)
	}
	changed := command
	changed.Text += " changed"
	for _, invalid := range []interaction.Command{changed, steeringCommand(2, 0), steeringCommand(3, 1), steeringCommand(1, 1)} {
		if _, err := controller.Steer(f.ctx, []byte("first"), invalid); !errors.Is(err, persistence.ErrSteeringConflict) {
			t.Fatal("conflicting input accepted", err)
		}
	}
	if f.turn.calls.Load() != 1 {
		t.Fatal("replay or conflict reached native turn")
	}
	var exposed bool
	if err := f.pool.QueryRow(f.ctx, `SELECT bool_or(strpos(row_to_json(d)::text,$1)>0) FROM session_steering_decisions d`, command.Text).Scan(&exposed); err != nil || exposed {
		t.Fatal("decision audit retained private input", err)
	}
	for _, table := range []string{"session_steering_targets", "session_steering_decisions", "session_steering_acknowledgements"} {
		if _, err := f.pool.Exec(f.ctx, "DELETE FROM "+table); err == nil {
			t.Fatal("mutable steering history", table)
		}
	}
}

func TestSteeringConcurrentControllersPreserveCommandOrder(t *testing.T) {
	f := newSteeringFixture(t)
	first := f.bind(t, `permit(principal,action,resource);`)
	actor := steeringPrincipal(t, f.target.IsolationDomainID)
	f.accounts["second"] = actor
	second, err := f.session.Connect(f.ctx, []byte("second"))
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	f.turn.send = func(ctx context.Context, _ string) error {
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	cmd := steeringCommand(1, 0)
	finished := make(chan error, 1)
	go func() { _, err := first.Steer(f.ctx, []byte("first"), cmd); finished <- err }()
	select {
	case <-entered:
	case err := <-finished:
		t.Fatal("first command failed", err)
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	if replay, err := first.Steer(f.ctx, []byte("first"), cmd); err != nil || replay.Status != persistence.SteeringUnknown {
		t.Fatal("in-flight replay was not fenced", err)
	}
	if _, err := second.Steer(f.ctx, []byte("second"), steeringCommand(1, 1)); !errors.Is(err, persistence.ErrSteeringUnknown) {
		t.Fatal("overlapping command admitted", err)
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	f.turn.send = nil
	if _, err := second.Steer(f.ctx, []byte("second"), steeringCommand(1, 0)); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("stale controller overwrote first command", err)
	}
	receipt, err := second.Steer(f.ctx, []byte("second"), steeringCommand(1, 1))
	if err != nil || receipt.ActorID != actor.ID() || receipt.ServerSequence != 2 || f.turn.calls.Load() != 2 {
		t.Fatal("ordered second command lost authorship", err)
	}
}

func TestSteeringRevocationAndLossFenceNativeDelivery(t *testing.T) {
	f := newSteeringFixture(t)
	controller := f.bind(t, `permit(principal == DataGround::User::"`+f.actor.ID()+`",action,resource);`)
	f.accounts["observer"] = steeringPrincipal(t, f.target.IsolationDomainID)
	observer, err := f.session.Connect(f.ctx, []byte("observer"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := steeringCommand(1, 0)
	if _, err := observer.Steer(f.ctx, []byte("observer"), cmd); !errors.Is(err, authz.ErrDenied) {
		t.Fatal("observer inherited steering", err)
	}
	allow := f.policy
	revoked, err := authz.NewSteeringPolicy(f.target, "withdrawn", []byte(`forbid(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	f.policy = func(ctx context.Context, target authz.SteeringTarget) *authz.SteeringPolicy {
		f.policy = func(context.Context, authz.SteeringTarget) *authz.SteeringPolicy { return revoked }
		return allow(ctx, target)
	}
	withheld, err := controller.Steer(f.ctx, []byte("first"), cmd)
	if !errors.Is(err, authz.ErrDenied) || withheld.Status != persistence.SteeringWithheld || f.turn.calls.Load() != 0 {
		t.Fatal("revoked controller reached turn", err)
	}
	if _, err := controller.Steer(f.ctx, []byte("first"), cmd); !errors.Is(err, authz.ErrDenied) {
		t.Fatal("revoked controller read old receipt", err)
	}
	f.policy = allow
	if replay, err := controller.Steer(f.ctx, []byte("first"), cmd); err != nil || replay != withheld {
		t.Fatal("grant restoration retried a withheld command", err)
	}
	f.turn.send = func(context.Context, string) error { return errors.New("private native error") }
	next := steeringCommand(2, 1)
	unknown, err := controller.Steer(f.ctx, []byte("first"), next)
	if !errors.Is(err, persistence.ErrSteeringUnknown) || strings.Contains(err.Error(), "private") || unknown.Status != persistence.SteeringUnknown {
		t.Fatal("ambiguous effect lost safe classification")
	}
	if replay, err := f.gateway(t, persistence.NewRepository(f.pool)).Recover(f.ctx, f.target, []byte("first"), next); err != nil || replay != unknown {
		t.Fatal("ambiguous command changed on recovery", err)
	}
	if _, err := controller.Steer(f.ctx, []byte("first"), steeringCommand(3, 2)); !errors.Is(err, persistence.ErrSteeringUnknown) || f.turn.calls.Load() != 1 {
		t.Fatal("unobserved effect was repeated or bypassed", err)
	}
}

func TestSteeringCannotCombineControllersOrBypassAudit(t *testing.T) {
	f := newSteeringFixture(t)
	controller := f.bind(t, `permit(principal,action,resource);`)
	cmd := steeringCommand(1, 0)
	request := authz.SteeringRequest{Target: f.target, ConnectionID: identity.New("con"), CommandID: cmd.ID, CorrelationID: identity.New("cor"), ClientSequence: 1}
	policy := f.policy(f.ctx, f.target)
	entry, err := policy.Decide(f.ctx, f.actor, request, authz.SteeringEntry)
	if err != nil {
		t.Fatal(err)
	}
	_, reservation, err := f.repo.AdmitSteering(f.ctx, entry, sha256.Sum256([]byte(cmd.Text)), f.owner)
	if err != nil || reservation == nil {
		t.Fatal("missing reservation", err)
	}
	other := steeringPrincipal(t, f.target.IsolationDomainID)
	if _, err := f.repo.AuthorizeSteeringEffect(f.ctx, reservation, func(ctx context.Context) (authz.SteeringDecision, error) {
		return policy.Decide(ctx, other, request, authz.SteeringEffect)
	}); !errors.Is(err, authz.ErrInvalid) {
		t.Fatal("another controller supplied an effect decision", err)
	}
	// Simulate failure after reservation but before the delivery decision.
	if _, err := f.pool.Exec(f.ctx, `ALTER TABLE session_steering_decisions ADD CONSTRAINT fail_effect CHECK (phase <> 'effect')`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.AuthorizeSteeringEffect(f.ctx, reservation, func(ctx context.Context) (authz.SteeringDecision, error) {
		return policy.Decide(ctx, f.actor, request, authz.SteeringEffect)
	}); err == nil {
		t.Fatal("missing audit authorized delivery")
	}
	if replay, err := controller.Steer(f.ctx, []byte("first"), cmd); err != nil || replay.Status != persistence.SteeringUnknown || f.turn.calls.Load() != 0 {
		t.Fatal("replay reconstructed lost delivery authority", err)
	}
}

func TestSteeringAcknowledgementLossDoesNotRetry(t *testing.T) {
	f := newSteeringFixture(t)
	controller := f.bind(t, `permit(principal,action,resource);`)
	if _, err := f.pool.Exec(f.ctx, `ALTER TABLE session_steering_acknowledgements ADD CONSTRAINT fail_ack CHECK (false)`); err != nil {
		t.Fatal(err)
	}
	cmd := steeringCommand(1, 0)
	receipt, err := controller.Steer(f.ctx, []byte("first"), cmd)
	if !errors.Is(err, persistence.ErrSteeringUnknown) || receipt.Status != persistence.SteeringUnknown || f.turn.calls.Load() != 1 {
		t.Fatal("missing acknowledgement masked", err)
	}
	if _, err := f.pool.Exec(f.ctx, `ALTER TABLE session_steering_acknowledgements DROP CONSTRAINT fail_ack`); err != nil {
		t.Fatal(err)
	}
	if replay, err := controller.Steer(f.ctx, []byte("first"), cmd); err != nil || replay != receipt || f.turn.calls.Load() != 1 {
		t.Fatal("new delivery after storage recovered", err)
	}
}

func TestSteeringDisconnectedCallerDoesNotLoseAcknowledgement(t *testing.T) {
	f := newSteeringFixture(t)
	controller := f.bind(t, `permit(principal,action,resource);`)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	f.turn.send = func(context.Context, string) error { cancel(); return nil }
	cmd := steeringCommand(1, 0)
	receipt, err := controller.Steer(ctx, []byte("first"), cmd)
	if err != nil || receipt.Status != persistence.SteeringAcknowledged {
		t.Fatal("lost acknowledged command", err)
	}
	if replay, err := f.gateway(t, f.repo).Recover(f.ctx, f.target, []byte("first"), cmd); err != nil || replay != receipt {
		t.Fatal("recovery lost acknowledgement", err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE service_revisions SET state='retired' WHERE isolation_domain_id=$1 AND id=$2`, f.target.IsolationDomainID, f.target.RevisionID); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Steer(f.ctx, []byte("first"), steeringCommand(2, 1)); !errors.Is(err, persistence.ErrSteeringConflict) || f.turn.calls.Load() != 1 {
		t.Fatal("retired revision accepted new work", err)
	}
}
