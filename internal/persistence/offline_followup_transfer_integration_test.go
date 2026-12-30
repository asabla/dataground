package persistence_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func (f *checkpointFixture) exerciseTransfer(t *testing.T, db *sql.DB, inv *runtimeQuestionFixture, route authz.HostRoute, launch string, original *persistence.OfflineCheckpointStore, replace func() *persistence.OfflineCheckpointStore) {
	t.Helper()
	ctx := t.Context()
	token := []byte("owner")
	target, err := authz.NewFollowupTarget(f.target, identity.New("trn"), "synthetic transfer")
	if err != nil {
		t.Fatal(err)
	}
	start, err := authz.NewFollowupPolicy(target, "input", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	original, err = original.WithFollowupPolicy(func(context.Context, authz.CheckpointTarget, string) *authz.FollowupPolicy { return start })
	if err != nil {
		t.Fatal(err)
	}
	p, err := original.ReserveFollowup(ctx, target, launch, token, verifyCheckpoint)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := authz.NewFollowupReconciliationPolicy(target, "replacement", []byte(`permit(principal,action==DataGround::Action::"reconcileRecoveredTurn",resource);`))
	if err != nil {
		t.Fatal(err)
	}
	current := policy
	allow := func(s *persistence.OfflineCheckpointStore) *persistence.OfflineCheckpointStore {
		t.Helper()
		bound, err := s.WithFollowupReconciliationPolicy(func(context.Context, authz.CheckpointTarget, string) *authz.FollowupPolicy { return current })
		if err != nil {
			t.Fatal(err)
		}
		return bound
	}
	reconcile := func(s *persistence.OfflineCheckpointStore, want string, failure error) {
		t.Helper()
		status, err := s.ReconcileFollowup(ctx, target, token, verifyCheckpoint)
		if !errors.Is(err, failure) || status != want {
			t.Fatal("unexpected reconciliation", status, err)
		}
	}
	reconcile(original, "", authz.ErrInvalid)
	reconcile(allow(original), "", persistence.ErrCheckpointUnavailable)
	next := allow(replace())
	if _, err := p.Renew(ctx); !errors.Is(err, persistence.ErrLeaseLost) {
		t.Fatal("lost worker renewed", err)
	}
	current = start
	reconcile(next, "", authz.ErrUnavailable)
	current = policy
	if status, err := next.ReconcileFollowup(ctx, target, token, func(context.Context) ([32]byte, error) { current = nil; return [32]byte{1}, nil }); status != "" || !errors.Is(err, authz.ErrUnavailable) {
		t.Fatal("withdrawn at effect", err)
	}
	current = policy
	if _, err := next.ReconcileFollowup(ctx, target, token, func(context.Context) ([32]byte, error) { return [32]byte{2}, nil }); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("workspace drift", err)
	}
	// Both workers can receive the same pending result for one lease. Neither
	// receives input authority. Only the independent owner can supply evidence.
	results := make(chan error, 2)
	for range 2 {
		go func() {
			status, err := next.ReconcileFollowup(ctx, target, token, verifyCheckpoint)
			if err == nil && status != "pending" {
				err = errors.New("guessed terminal status")
			}
			results <- err
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Record(ctx, "failed"); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("stale worker decided outcome", err)
	}
	again := allow(replace())
	reconcile(next, "", persistence.ErrLeaseLost)
	reconcile(again, "pending", nil)
	evidence := dgruntime.FollowupObservation{LaunchID: launch, Binding: [32]byte{1}, EvidenceDigest: [32]byte{2}, Status: "interrupted"}
	other := evidence
	other.LaunchID = identity.New("cor")
	if err := inv.repository.RecordFollowupObservation(ctx, target, route, other); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("substituted launch", err)
	}
	changed := target
	changed.PromptDigest[0] ^= 1
	if err := inv.repository.RecordFollowupObservation(ctx, changed, route, evidence); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("substituted input", err)
	}
	for range 2 {
		if err := inv.repository.RecordFollowupObservation(ctx, target, route, evidence); err != nil {
			t.Fatal(err)
		}
	}
	other = evidence
	other.Status = "completed"
	if err := inv.repository.RecordFollowupObservation(ctx, target, route, other); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("conflicting observation", err)
	}
	for range 2 {
		reconcile(again, "interrupted", nil)
	}
	var transfers, outcomes int
	if err := db.QueryRowContext(ctx, `SELECT count(*),count(o.status) FROM offline_followup_transfers x
        LEFT JOIN offline_followup_outcomes o ON (o.isolation_domain_id,o.session_id,o.checkpoint_id,o.transfer_id)
            =(x.isolation_domain_id,x.session_id,x.checkpoint_id,x.correlation_id)
        WHERE x.isolation_domain_id=$1 AND x.session_id=$2 AND x.checkpoint_id=$3`, target.IsolationDomainID, target.SessionID, target.CheckpointID).Scan(&transfers, &outcomes); err != nil || transfers != 2 || outcomes != 1 {
		t.Fatal("duplicate ownership or outcome", transfers, outcomes, err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM offline_followup_transfers"); err == nil {
		t.Fatal("mutable transfer")
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM offline_followup_observations"); err == nil {
		t.Fatal("mutable observation")
	}
	if err := persistence.MigrateDownTo(ctx, db, 103); err == nil || !strings.Contains(err.Error(), "cannot discard offline followup transfer history") {
		t.Fatal("downgrade discarded transfers", err)
	}
}
