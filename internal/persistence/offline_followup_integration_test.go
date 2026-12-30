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

func (f *checkpointFixture) exerciseFollowup(t *testing.T, db *sql.DB, store *persistence.OfflineCheckpointStore, launch string, inv *runtimeQuestionFixture, revoke, grant persistence.ProviderCredentialGrantChange, expireDuringRenewal bool) {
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
	var onVerify func()
	workspace := [32]byte{1}
	verify := func(context.Context) ([32]byte, error) {
		if onVerify != nil {
			onVerify()
		}
		return workspace, nil
	}
	attempts := make(chan result, 2)
	for range 2 {
		go func() {
			p, err := worker.ReserveFollowup(ctx, target, launch, token, verify)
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
	p := first.permit
	if p.Renew == nil || p.Check == nil {
		t.Fatal("missing supervision")
	}
	noRenew := func(want error) {
		t.Helper()
		if deadline, err := p.Renew(ctx); !errors.Is(err, want) || !deadline.IsZero() {
			t.Fatal("unexpected renewal", deadline, err)
		}
	}
	if err := persistence.MigrateDownTo(ctx, db, 101); err == nil || !strings.Contains(err.Error(), "cannot discard offline followup history") {
		t.Fatal("downgrade discarded turn reservation", err)
	}
	var short time.Time
	if err := db.QueryRowContext(ctx, `UPDATE invocation_execution_operations SET lease_expires_at=clock_timestamp()+interval '8 seconds'
  WHERE isolation_domain_id=$1 AND id=$2 RETURNING lease_expires_at`, target.IsolationDomainID, inv.claim.ID).Scan(&short); err != nil {
		t.Fatal(err)
	}
	workspace[0] = 2
	noRenew(persistence.ErrCheckpointUnavailable)
	workspace[0] = 1
	onVerify = func() { current = nil }
	noRenew(authz.ErrUnavailable)
	onVerify = nil
	current = permit
	revoke.Generation, revoke.CorrelationID = 4, identity.New("cor")
	if err := inv.repository.ChangeProviderCredentialGrant(ctx, revoke); err != nil {
		t.Fatal(err)
	}
	noRenew(persistence.ErrProviderCredentialUnauthorized)
	grant.Generation, grant.CorrelationID = 5, identity.New("cor")
	grant.ExpiresAt = time.Now().UTC().Truncate(time.Microsecond).Add(20 * time.Second)
	if err := inv.repository.ChangeProviderCredentialGrant(ctx, grant); err != nil {
		t.Fatal(err)
	}
	if err := p.Check(ctx); err != nil {
		t.Fatal(err)
	}
	var expiry time.Time
	if err := db.QueryRowContext(ctx, `SELECT lease_expires_at FROM invocation_execution_operations WHERE isolation_domain_id=$1 AND id=$2`, target.IsolationDomainID, inv.claim.ID).Scan(&expiry); err != nil || !expiry.Equal(short) {
		t.Fatal("denial or final check moved lease", expiry, err)
	}
	renewed, err := p.Renew(ctx)
	if err != nil || !renewed.After(short) || renewed.After(grant.ExpiresAt.Add(time.Millisecond)) {
		t.Fatal("wrong renewed deadline", renewed, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT n.lease_expires_at FROM offline_followup_renewals n
  JOIN offline_followup_reservations r ON (r.isolation_domain_id,r.session_id,r.checkpoint_id,r.correlation_id)
   =(n.isolation_domain_id,n.session_id,n.checkpoint_id,n.reservation_id)
  WHERE r.turn_id=$1`, target.TurnID).Scan(&expiry); err != nil || !expiry.Equal(grant.ExpiresAt) {
		t.Fatal("missing grant-bounded renewal", expiry, err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM offline_followup_renewals"); err == nil {
		t.Fatal("mutable renewals")
	}
	afterReceipt := persistence.ErrCheckpointUnavailable
	if expireDuringRenewal {
		// Expire the claim after entry. Even this permit can no longer renew.
		onVerify = func() {
			if _, err := db.ExecContext(ctx, `UPDATE invocation_execution_operations SET lease_expires_at=clock_timestamp()-interval '1 second'
    WHERE isolation_domain_id=$1 AND id=$2`, target.IsolationDomainID, inv.claim.ID); err != nil {
				t.Fatal(err)
			}
		}
		noRenew(persistence.ErrLeaseLost)
		onVerify = nil
		afterReceipt = persistence.ErrLeaseLost
	}
	// Historical observation must still work when the lease is lost.
	for range 2 {
		if err := first.permit.Record(ctx, "interrupted"); err != nil {
			t.Fatal(err)
		}
	}
	noRenew(afterReceipt)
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
	if err := persistence.MigrateDownTo(ctx, db, 102); err == nil || !strings.Contains(err.Error(), "cannot discard offline followup renewal history") {
		t.Fatal("downgrade discarded turn receipt", err)
	}
}
