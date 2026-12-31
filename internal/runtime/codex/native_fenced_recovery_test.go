package codex_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
)

// Commit the fence and revoke the fixture grant in a separate process.
// No replacement lease or reconciliation attempt exists at this boundary.
func (input recoveryInput) fenceDestination(t *testing.T, ctx context.Context, url string) {
	t.Helper()
	f := input.Fixture
	if !f.PriorRoute.Valid() || !f.Route.Valid() || f.Host != f.Route.Destination || f.PriorRoute.Destination != f.Route.Source || !f.RecordedOnly || f.PriorRoute.WitnessKey != f.Route.WitnessKey {
		t.Fatal("wrong replacement placement")
	}
	pool, err := persistence.OpenPool(ctx, url)
	if err != nil {
		t.Fatal("missing witness database")
	}
	defer pool.Close()
	repo := persistence.NewRepository(pool)
	if err := repo.RecordFollowupFence(ctx, f.followupTarget(t), f.PriorRoute, f.Host, input.Fence, input.Signature); err != nil {
		t.Fatal("destination fence", err)
	}
	changeFixtureGrant(t, ctx, repo, f.Scope.IsolationDomainID, identity.Derived("rev", f.Scope.SessionID), 2, "revoke")
}

func (f supervisorFixture) checkFencedRecovery(t *testing.T, ctx context.Context, pool *pgxpool.Pool, mode string) {
	t.Helper()
	target := f.followupTarget(t)
	vault := f.vault(t, pool, mode)
	if status, err := vault.ReconcileRelocatedFollowup(ctx, f.Scope, target, f.Credential[:]); status != "" || !errors.Is(err, persistence.ErrProviderCredentialUnauthorized) {
		t.Fatal("revocation did not block recovery", err)
	}
	var denied bool
	err := pool.QueryRow(ctx, `SELECT EXISTS (
        SELECT 1 FROM provider_credential_authorization_decisions
        WHERE isolation_domain_id=$1 AND revision_id=$4 AND operation_id=$5
          AND grant_generation=2 AND outcome='denied' AND phase='effect')
        AND NOT EXISTS (SELECT 1 FROM offline_followup_transfers
          WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3)
        AND NOT EXISTS (SELECT 1 FROM offline_followup_outcomes
          WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3)
        AND EXISTS (SELECT 1 FROM offline_followup_fences
          WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3
            AND replacement_host=$6 AND last_fencing_token + 1 = $7)`,
		target.IsolationDomainID, target.SessionID, target.CheckpointID, f.Invocation.Scope.RevisionID, f.Invocation.Claim.ID, f.Host, f.Invocation.Claim.FencingToken).Scan(&denied)
	if err != nil || !denied {
		t.Fatal("missing fenced lease or denied grant receipt", err)
	}
	changeFixtureGrant(t, ctx, persistence.NewRepository(pool), target.IsolationDomainID, f.Invocation.Scope.RevisionID, 3, "activate")

	// A fresh grant and a higher lease cannot revive the lost placement.
	old := f
	old.Host, old.Route, old.PriorRoute = f.PriorRoute.Destination, f.PriorRoute, authz.HostRoute{}
	previous := old.vault(t, pool, mode)
	if status, err := previous.ReconcileRecordedFollowup(ctx, old.Scope, target, old.Credential[:]); status != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("fenced destination reconciled", err)
	}
}
