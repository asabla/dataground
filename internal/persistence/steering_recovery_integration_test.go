package persistence_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/interaction"
	"github.com/asabla/dataground/internal/persistence"
)

func TestSteeringRecoveryFencesUnclaimedInputWithoutNativeHandle(t *testing.T) {
	f := newSteeringFixture(t)
	old := f.bind(t, "permit(principal,action,resource);")
	repo := persistence.NewRepository(f.pool)
	replacement := f.gateway(t, repo)
	if _, err := repo.ReconcileSteeringOwner(f.ctx, f.target); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("reconciled live lease", err)
	}
	cmd := steeringCommand(1, 0)
	req := authz.SteeringRequest{Target: f.target, ConnectionID: identity.New("con"), CommandID: cmd.ID, CorrelationID: identity.New("cor"), ClientSequence: 1}
	entry, err := f.policy(f.ctx, f.target).Decide(f.ctx, f.actor, req, authz.SteeringEntry)
	if err != nil {
		t.Fatal(err)
	}
	_, reserved, err := f.repo.AdmitSteering(f.ctx, entry, sha256.Sum256([]byte(cmd.Text)), f.owner)
	if err != nil || reserved == nil {
		t.Fatal(err)
	}
	f.expireOwner(t)
	fake := persistence.SteeringRecovery{Target: f.target, Generation: 1}
	if _, err := replacement.Reclaim(f.ctx, fake, f.turn, persistence.NewSteeringOwner()); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("skipped reconciliation", err)
	}
	recovered, err := repo.ReconcileSteeringOwner(f.ctx, f.target)
	if err != nil || recovered.LastStatus != persistence.SteeringWithheld || recovered.ServerVersion != 1 || recovered.Generation != 1 {
		t.Fatal("lost unclaimed reservation", err)
	}
	if again, err := repo.ReconcileSteeringOwner(f.ctx, f.target); err != nil || again != recovered {
		t.Fatal("reconciliation changed history", err)
	}
	receipt, err := replacement.Recover(f.ctx, f.target, []byte("first"), cmd)
	if err != nil || receipt.Status != persistence.SteeringWithheld || receipt.Request != req {
		t.Fatal("replayed unclaimed input", err)
	}
	if _, err := replacement.Reclaim(f.ctx, recovered, &syntheticSteeringTurn{binding: [32]byte{1}}, persistence.NewSteeringOwner()); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("unrelated runtime acquired turn", err)
	}
	// Rewinding the database clock must never revive an observed expiration.
	if _, err := f.pool.Exec(f.ctx, `UPDATE session_steering_owners SET expires_at=clock_timestamp()+interval '1 minute' WHERE session_id=$1`, f.target.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.session.Heartbeat(f.ctx); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("expired owner revived", err)
	}
	if _, err := replacement.Reclaim(f.ctx, recovered, f.turn, f.owner); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("old owner recycled", err)
	}
	claimed, err := replacement.Reclaim(f.ctx, recovered, f.turn, persistence.NewSteeringOwner())
	if err != nil || claimed.Active == nil || claimed.Retired != nil {
		t.Fatal("missing replacement", err)
	}
	if _, err := f.repo.AuthorizeSteeringEffect(f.ctx, reserved, func(context.Context) (authz.SteeringDecision, error) {
		t.Fatal("stale claim reached policy")
		return authz.SteeringDecision{}, nil
	}); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("late claim succeeded", err)
	}
	if _, err := old.Steer(f.ctx, []byte("first"), cmd); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("previous controller survived", err)
	}
	fresh, err := claimed.Active.Connect(f.ctx, []byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := fresh.Steer(f.ctx, []byte("first"), steeringCommand(1, 1)); err != nil || got.ServerSequence != 2 || f.turn.calls.Load() != 1 {
		t.Fatal("replacement lost command ordering", err)
	}
	if page, err := repo.ExpiredSteeringTurns(f.ctx, f.target.IsolationDomainID, "", 10); err != nil || len(page) != 0 {
		t.Fatal("superseded generation still due", err)
	}
}

func TestSteeringRecoveryDiscoveryAndRetention(t *testing.T) {
	f := newSteeringFixture(t)
	f.bind(t, "permit(principal,action,resource);")
	repo := persistence.NewRepository(f.pool)
	f.expireOwner(t)
	overdue, err := repo.ExpiredSteeringTurns(f.ctx, f.target.IsolationDomainID, "", 1)
	if err != nil || len(overdue) != 1 || overdue[0] != f.target {
		t.Fatal("lost worker after restart", err)
	}
	if page, err := repo.ExpiredSteeringTurns(f.ctx, f.target.IsolationDomainID, f.target.SessionID, 1); err != nil || len(page) != 0 {
		t.Fatal("repeated page", err)
	}
	if page, err := repo.ExpiredSteeringTurns(f.ctx, identity.New("iso"), "", 10); err != nil || len(page) != 0 {
		t.Fatal("discovery crossed domains", err)
	}
	if _, err := repo.ReconcileSteeringOwner(f.ctx, overdue[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, "DELETE FROM session_steering_expirations WHERE session_id=$1", f.target.SessionID); err == nil {
		t.Fatal("mutable expiration history")
	}
	db, err := persistence.OpenSQL(f.ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(f.ctx, db, 91); err == nil || !strings.Contains(err.Error(), "cannot discard steering expiration history") {
		t.Fatal("lost expiry evidence", err)
	}
}

func TestSteeringRecoveryElectsOneReplacementAndReplaysLostReply(t *testing.T) {
	f := newSteeringFixture(t)
	f.bind(t, "permit(principal,action,resource);")
	f.expireOwner(t)
	recovery, err := f.repo.ReconcileSteeringOwner(f.ctx, f.target)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		owner persistence.SteeringOwner
		err   error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		gateway := f.gateway(t, persistence.NewRepository(f.pool))
		go func() {
			<-start
			owner := persistence.NewSteeringOwner()
			_, err := gateway.Reclaim(f.ctx, recovery, f.turn, owner)
			results <- result{owner, err}
		}()
	}
	close(start)
	win, lose := <-results, <-results
	if win.err != nil {
		win, lose = lose, win
	}
	if win.err != nil || !errors.Is(lose.err, persistence.ErrSteeringConflict) {
		t.Fatal("ambiguous owner", win.err, lose.err)
	}
	gateway := f.gateway(t, f.repo)
	claimed, err := gateway.Reclaim(f.ctx, recovery, f.turn, win.owner)
	if err != nil || claimed.Active == nil {
		t.Fatal("lost reply could not be recovered", err)
	}
	if _, err := claimed.Active.Heartbeat(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.expireOwner(t)
	if _, err := gateway.Reclaim(f.ctx, recovery, f.turn, win.owner); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("stale reply revived owner", err)
	}
	next, err := f.repo.ReconcileSteeringOwner(f.ctx, f.target)
	if err != nil || next.Generation != 2 {
		t.Fatal("replay added a generation", err)
	}
	if _, err := gateway.Reclaim(f.ctx, recovery, f.turn, persistence.NewSteeringOwner()); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("stale observation reclaimed worker", err)
	}
}

func TestSteeringRecoveryCannotReplayAmbiguousDelivery(t *testing.T) {
	f := newSteeringFixture(t)
	old := f.bind(t, "permit(principal,action,resource);")
	gateway := f.gateway(t, persistence.NewRepository(f.pool))
	var current *interaction.Connection
	cmd := steeringCommand(1, 0)
	f.turn.send = func(context.Context, string) error {
		f.expireOwner(t)
		recovery, err := f.repo.ReconcileSteeringOwner(f.ctx, f.target)
		if err != nil || recovery.LastStatus != persistence.SteeringUnknown {
			t.Fatal("in-flight effect misclassified", err)
		}
		claimed, err := gateway.Reclaim(f.ctx, recovery, f.turn, persistence.NewSteeringOwner())
		if err != nil {
			t.Fatal(err)
		}
		current, err = claimed.Active.Connect(f.ctx, []byte("first"))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := current.Steer(f.ctx, []byte("first"), cmd); err != nil || got.Status != persistence.SteeringUnknown {
			t.Fatal("unsafe replay", err)
		}
		if _, err := current.Steer(f.ctx, []byte("first"), steeringCommand(1, 1)); !errors.Is(err, persistence.ErrSteeringUnknown) {
			t.Fatal("new input passed unknown result", err)
		}
		if _, err := claimed.Active.Retire(f.ctx, 1); !errors.Is(err, persistence.ErrSteeringUnknown) {
			t.Fatal("retired ambiguous effect", err)
		}
		return nil
	}
	ack, err := old.Steer(f.ctx, []byte("first"), cmd)
	if err != nil || ack.Status != persistence.SteeringAcknowledged || f.turn.calls.Load() != 1 {
		t.Fatal("late acknowledgement lost", err)
	}
	f.turn.send = nil
	if got, err := current.Steer(f.ctx, []byte("first"), cmd); err != nil || got != ack {
		t.Fatal("receipt changed", err)
	}
	if _, err := current.Steer(f.ctx, []byte("first"), steeringCommand(1, 1)); err != nil || f.turn.calls.Load() != 2 {
		t.Fatal("acknowledgement did not unblock replacement", err)
	}
}

func TestSteeringRecoveryPreservesRetirement(t *testing.T) {
	f := newSteeringFixture(t)
	f.bind(t, "permit(principal,action,resource);")
	prior, err := f.session.Retire(f.ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.expireOwner(t)
	recovery, err := f.repo.ReconcileSteeringOwner(f.ctx, f.target)
	if err != nil || !recovery.Retired {
		t.Fatal(err)
	}
	gateway := f.gateway(t, persistence.NewRepository(f.pool))
	forged := recovery
	forged.Retired = false
	if _, err := gateway.Reclaim(f.ctx, forged, f.turn, persistence.NewSteeringOwner()); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("retired turn revived", err)
	}
	claimed, err := gateway.Reclaim(f.ctx, recovery, f.turn, persistence.NewSteeringOwner())
	if err != nil || claimed.Active != nil || claimed.Retired == nil {
		t.Fatal("lost handoff", err)
	}
	next := &syntheticSteeringTurn{previous: f.turn, binding: [32]byte{2}}
	id := identity.New("trn")
	if _, err := prior.AttachNext(f.ctx, id, next); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("stale handoff accepted", err)
	}
	if _, err := claimed.Retired.AttachNext(f.ctx, id, next); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.ReconcileSteeringOwner(f.ctx, f.target); !errors.Is(err, persistence.ErrSteeringLeaseLost) {
		t.Fatal("older turn selected", err)
	}
}
