package persistence_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
)

func (f *steeringFixture) expireOwner(t *testing.T) {
	t.Helper()
	result, err := f.pool.Exec(f.ctx, `UPDATE session_steering_owners SET expires_at=clock_timestamp()-interval '1 second'
 WHERE isolation_domain_id=$1 AND session_id=$2 AND turn_id=$3 AND expires_at>clock_timestamp()`,
		f.target.IsolationDomainID, f.target.SessionID, f.target.TurnID)
	if err != nil || result.RowsAffected() != 1 {
		t.Fatal("failed to expire exactly one owner", err)
	}
}

func TestSteeringHeartbeatCannotResurrectExpiredAuthority(t *testing.T) {
	f := newSteeringFixture(t)
	conn := f.bind(t, "permit(principal,action,resource);")
	if _, err := f.repo.RenewSteeringOwner(f.ctx, f.target, persistence.NewSteeringOwner()); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("another worker renewed the lease", err)
	}
	foreign := f.target
	foreign.IsolationDomainID = identity.New("iso")
	if _, err := f.repo.RenewSteeringOwner(f.ctx, foreign, f.owner); !errors.Is(err, persistence.ErrSteeringMissing) {
		t.Fatal("lease crossed domains", err)
	}
	var initial time.Time
	if err := f.pool.QueryRow(f.ctx, "SELECT expires_at FROM session_steering_owners WHERE session_id=$1", f.target.SessionID).Scan(&initial); err != nil {
		t.Fatal(err)
	}
	renewed, err := f.session.Heartbeat(f.ctx)
	if err != nil || !renewed.After(initial) {
		t.Fatal("lease failed to advance", err)
	}
	cmd := steeringCommand(1, 0)
	f.turn.send = func(context.Context, string) error { f.expireOwner(t); return nil }
	receipt, err := conn.Steer(f.ctx, []byte("first"), cmd)
	if err != nil || receipt.Status != persistence.SteeringAcknowledged {
		t.Fatal("lost late acknowledgement", err)
	}
	if _, err := f.session.Heartbeat(f.ctx); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("renewed expired lease", err)
	}
	if _, err := f.session.Connect(f.ctx, []byte("first")); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("stale worker accepted connection", err)
	}
	if _, err := conn.Steer(f.ctx, []byte("first"), steeringCommand(2, 1)); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("stale controller steered", err)
	}
	if _, err := f.session.Retire(f.ctx, 1); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("stale controller retired turn", err)
	}
	if got, err := f.gateway(t, f.repo).Recover(f.ctx, f.target, []byte("first"), cmd); err != nil || got != receipt || f.turn.calls.Load() != 1 {
		t.Fatal("recovery changed delivery", err)
	}
}

func TestSteeringOwnerExpiresDuringPolicyLookup(t *testing.T) {
	f := newSteeringFixture(t)
	conn := f.bind(t, "permit(principal,action,resource);")
	lookup := f.policy
	calls := 0
	f.policy = func(ctx context.Context, target authz.SteeringTarget) *authz.SteeringPolicy {
		calls++
		if calls == 2 {
			f.expireOwner(t)
		}
		return lookup(ctx, target)
	}
	receipt, err := conn.Steer(f.ctx, []byte("first"), steeringCommand(1, 0))
	if !errors.Is(err, persistence.ErrSteeringLeaseLost) || receipt.Status != persistence.SteeringUnknown || f.turn.calls.Load() != 0 {
		t.Fatal("stale policy authorized delivery", err)
	}
	var effects int
	if err := f.pool.QueryRow(f.ctx, "SELECT count(*) FROM session_steering_decisions WHERE phase='effect'").Scan(&effects); err != nil || effects != 0 {
		t.Fatal("late effect recorded", err)
	}
}

func TestSteeringExpiredHandoffRejectsSuccessor(t *testing.T) {
	f := newSteeringFixture(t)
	f.bind(t, "permit(principal,action,resource);")
	retired, err := f.session.Retire(f.ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.expireOwner(t)
	next := &syntheticSteeringTurn{previous: f.turn, binding: [32]byte{1}}
	if _, err := retired.AttachNext(f.ctx, identity.New("trn"), next); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("stale handoff accepted", err)
	}
}

func TestSteeringLegacyReceiptsRemainReadOnly(t *testing.T) {
	f := newSteeringFixture(t)
	db, err := persistence.OpenSQL(f.ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(f.ctx, db, 89); err != nil {
		t.Fatal(err)
	}
	scope := f.target
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO session_steering_targets
 (isolation_domain_id,session_id,service_id,revision_id,turn_id) VALUES ($1,$2,$3,$4,$5)`,
		scope.IsolationDomainID, scope.SessionID, scope.ServiceID, scope.RevisionID, scope.TurnID); err != nil {
		t.Fatal(err)
	}
	cmd := steeringCommand(1, 0)
	digest := sha256.Sum256([]byte(cmd.Text))
	connection, correlation := identity.New("con"), identity.New("cor")
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO session_steering_decisions
 (isolation_domain_id,session_id,id,command_id,connection_id,client_sequence,expected_version,actor_id,actor_kind,
 correlation_id,phase,policy_contract,policy_set_id,policy_digest,outcome,server_sequence,input_digest)
 VALUES ($1,$2,$3,$4,$5,1,0,$6,$7,$8,'entry','dataground.session-steering-policy/v1','controllers',
 'sha256:'||repeat('0',64),'allowed',1,$9)`, scope.IsolationDomainID, scope.SessionID, identity.New("std"), cmd.ID, connection, f.actor.ID(), f.actor.Kind(), correlation, digest[:]); err != nil {
		t.Fatal(err)
	}
	if err := persistence.MigrateUp(f.ctx, db); err != nil {
		t.Fatal(err)
	}
	policy, err := authz.NewSteeringPolicy(scope, "controllers", []byte("permit(principal,action,resource);"))
	if err != nil {
		t.Fatal(err)
	}
	f.policy = func(context.Context, authz.SteeringTarget) *authz.SteeringPolicy { return policy }
	got, err := f.gateway(t, f.repo).Recover(f.ctx, scope, []byte("first"), cmd)
	if err != nil || got.Request.Target != scope || got.Request.CorrelationID != correlation || got.Request.ConnectionID != connection || got.Status != persistence.SteeringUnknown {
		t.Fatal("legacy receipt changed", err)
	}
	if err := f.repo.CheckSteeringOwner(f.ctx, scope, f.owner); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("migration manufactured ownership", err)
	}
}
