package codex_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
	"github.com/asabla/dataground/internal/runtime/codex"
)

// The outer harness can kill the entire destination PID namespace at either
// side of the database commit. No terminal status crosses the control pipe.
type captureNotice struct {
	EvidenceDigest [32]byte
	Fence          authz.OwnerFence
	Point          string
}

type captureBarrier struct {
	point   string
	writer  codex.FollowupObservationWriter
	process *nativeSessionProcess
}

func (b *captureBarrier) RecordFollowupObservation(ctx context.Context, target authz.FollowupTarget, route authz.HostRoute, evidence dgruntime.FollowupObservation) error {
	input := b.process.input
	input.mu.Lock()
	single := input.initializations == 1 && input.threads == 0 && input.resumes == 1 && input.turns == 1
	input.mu.Unlock()
	if !single || evidence.Status != "completed" {
		return codex.ErrCheckpoint
	}
	switch b.point {
	case afterObservation:
		if err := b.writer.RecordFollowupObservation(ctx, target, route, evidence); err != nil {
			return err
		}
	case beforeObservation:
	default:
		return codex.ErrCheckpoint
	}
	// The worker has not received the terminal notification. Never release
	// that notification if the harness misses its injection window.
	fence := authz.OwnerFence{Target: target.CheckpointTarget, AttemptID: evidence.LaunchID, Binding: evidence.Binding}
	if err := json.NewEncoder(os.Stdout).Encode(captureNotice{Fence: fence, Point: b.point, EvidenceDigest: evidence.EvidenceDigest}); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

func requireAbsentScratch(t *testing.T, root string) {
	t.Helper()
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected session scratch", err)
	}
}

func (input recoveryInput) reconcileAfterLoss(t *testing.T, ctx context.Context, url, binary, root string) {
	t.Helper()
	f := input.Fixture
	if !f.Route.Valid() || f.Host != f.Route.Destination || f.Scope.WorkingDir != filepath.Join(root, "workspace") {
		t.Fatal("wrong reconciliation host")
	}
	mode := "pending"
	expected := 0
	switch input.CrashAt {
	case afterObservation:
		mode = "reconciled"
		expected = 1
	case beforeObservation:
	default:
		t.Fatal("unknown observation barrier")
	}
	if f.RecordedOnly {
		// A new tmpfs must contain neither the session directory nor its
		// native home. Reconciliation must leave that tree absent.
		requireAbsentScratch(t, root)
		defer requireAbsentScratch(t, root)
	} else if err := os.RemoveAll(filepath.Join(root, "home")); err != nil {
		t.Fatal(err)
	}
	pool, err := persistence.OpenPool(ctx, url)
	if err != nil {
		t.Fatal("missing recovery database")
	}
	defer pool.Close()
	var reservations, observations, outcomes, matching int
	err = pool.QueryRow(ctx, `SELECT count(*),count(e.status),count(o.status),
               count(*) FILTER (WHERE e.reservation_id=r.correlation_id AND e.launch_id=$5 AND e.evidence_digest=$6)
        FROM offline_followup_reservations r
        LEFT JOIN offline_followup_observations e USING(isolation_domain_id,session_id,checkpoint_id)
        LEFT JOIN offline_followup_outcomes o USING(isolation_domain_id,session_id,checkpoint_id)
        WHERE r.isolation_domain_id=$1 AND r.session_id=$2 AND r.checkpoint_id=$3 AND r.turn_id=$4`,
		f.Scope.IsolationDomainID, f.Scope.SessionID, f.CheckpointID, f.followupTarget(t).TurnID, input.Fence.AttemptID, input.EvidenceDigest[:]).Scan(&reservations, &observations, &outcomes, &matching)
	if err != nil || reservations != 1 || observations != expected || matching != expected || outcomes != 0 {
		t.Fatal("unexpected evidence after process loss", err)
	}
	// Moving to a third host expires the lease on the previous destination.
	// Same-host worker loss expires the local worker's lease instead.
	f.Invocation = f.claimRecovery(t, ctx, url, !f.PriorRoute.Valid())
	if f.PriorRoute.Valid() {
		if input.Signature != ([64]byte{}) {
			t.Fatal("replacement received witness signature")
		}
		f.checkFencedRecovery(t, ctx, pool, mode)
	}
	if input.WriteFailure != "" {
		if mode != "reconciled" || !f.PriorRoute.Valid() {
			t.Fatal("missing committed owner observation")
		}
		f.writeDuringFailover(t, ctx, pool)
		return
	}
	for range 2 {
		f.run(t, ctx, url, binary, mode)
	}
}
