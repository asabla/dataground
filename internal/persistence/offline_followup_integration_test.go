package persistence_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func (f *checkpointFixture) exerciseFollowup(t *testing.T, db *sql.DB, store *persistence.OfflineCheckpointStore, launch string) {
	t.Helper()
	ctx := t.Context()
	token := []byte("owner")
	target, err := authz.NewFollowupTarget(f.target, identity.New("trn"), "synthetic next turn")
	if err != nil {
		t.Fatal(err)
	}
	permit, err := authz.NewFollowupPolicy(target, "next", []byte(`permit(principal,action == DataGround::Action::"continueRecoveredSession",resource)
 when { context.hostID==context.destinationHostID && context.turnID=="`+target.TurnID+`" };`))
	if err != nil {
		t.Fatal(err)
	}
	reject := func(s *persistence.OfflineCheckpointStore, request authz.FollowupTarget, id string, verify func(context.Context) ([32]byte, error), want error) {
		t.Helper()
		granted, err := s.ReserveFollowup(ctx, request, id, token, verify)
		if !errors.Is(err, want) || granted.Record != nil || !granted.Deadline.IsZero() {
			t.Fatal("unexpected turn permission", err)
		}
	}
	reject(store, target, launch, verifyCheckpoint, authz.ErrInvalid)
	current := permit
	worker, err := store.WithFollowupPolicy(func(context.Context, authz.CheckpointTarget, string) *authz.FollowupPolicy { return current })
	if err != nil {
		t.Fatal(err)
	}
	changed := target
	changed.PromptDigest[0] ^= 1
	reject(worker, changed, launch, verifyCheckpoint, authz.ErrUnavailable)
	reject(worker, target, identity.New("cor"), verifyCheckpoint, persistence.ErrCheckpointUnavailable)
	reject(worker, target, launch, func(context.Context) ([32]byte, error) { return [32]byte{9}, nil }, persistence.ErrCheckpointUnavailable)
	reject(worker, target, launch, func(ctx context.Context) ([32]byte, error) {
		current = nil
		return verifyCheckpoint(ctx)
	}, authz.ErrUnavailable)
	current, err = authz.NewFollowupPolicy(target, "limited", []byte(`permit(principal,action,resource) when {context.phase=="entry"};`))
	if err != nil {
		t.Fatal(err)
	}
	reject(worker, target, launch, verifyCheckpoint, authz.ErrDenied)
	current = permit
	type result struct {
		permit dgruntime.FollowupPermit
		err    error
	}
	attempts := make(chan result, 2)
	for range 2 {
		go func() {
			p, err := worker.ReserveFollowup(ctx, target, launch, token, verifyCheckpoint)
			attempts <- result{p, err}
		}()
	}
	first, second := <-attempts, <-attempts
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || first.permit.Record == nil || !first.permit.Deadline.After(time.Now()) || !errors.Is(second.err, persistence.ErrCheckpointUnavailable) || second.permit.Record != nil {
		t.Fatal("expected one committed turn reservation", first.err, second.err)
	}
	// Loss of an acknowledgement must not cause another start even when the
	// outcome is unknown. A terminal receipt can itself be safely retried.
	reject(worker, target, launch, verifyCheckpoint, persistence.ErrCheckpointUnavailable)
	for range 2 {
		if err := first.permit.Record(ctx, "interrupted"); err != nil {
			t.Fatal(err)
		}
	}
	if err := first.permit.Record(ctx, "completed"); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("rewrote interruption", err)
	}
	var status string
	if err := db.QueryRowContext(ctx, `SELECT o.status FROM offline_followup_outcomes o JOIN offline_followup_reservations r
 USING(isolation_domain_id,session_id,checkpoint_id,correlation_id) WHERE r.turn_id=$1`, target.TurnID).Scan(&status); err != nil || status != "interrupted" {
		t.Fatal("missing terminal receipt", err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM offline_followup_outcomes"); err == nil {
		t.Fatal("deleted interruption")
	}
	if err := persistence.MigrateDownTo(ctx, db, 101); err == nil || !strings.Contains(err.Error(), "cannot discard offline followup history") {
		t.Fatal("downgrade discarded turn receipt", err)
	}
}
