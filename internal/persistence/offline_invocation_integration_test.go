package persistence_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	"github.com/asabla/dataground/internal/reconcile"
	"github.com/asabla/dataground/internal/runtime/codex"
)

func TestOfflineInvocationFencesWorkerAtRelease(t *testing.T) {
	t.Run("terminal receipt", func(t *testing.T) { exerciseInvocationRecovery(t, "terminal") })
	t.Run("expired lease", func(t *testing.T) { exerciseInvocationRecovery(t, "expire") })
}

func TestOfflineFollowupTransfer(t *testing.T) {
	for _, scenario := range []string{"transfer", "recorded", "worker-only", "relocated", "relocated-pending"} {
		t.Run(scenario, func(t *testing.T) { exerciseInvocationRecovery(t, scenario) })
	}
}

func exerciseInvocationRecovery(t *testing.T, scenario string) {
	t.Helper()
	ctx := t.Context()
	inv := newRuntimeQuestionFixtureWithProfile(t, ctx, true, nil, reconcile.CodexAppServerRuntimeProfileV1)
	domain := inv.claim.IsolationDomainID
	_, policy := installQuestionAuthorizationFixture(t, ctx, inv, `permit(principal,action == DataGround::Action::"run",resource);`)
	now := time.Now().UTC().Truncate(time.Microsecond)
	grant := persistence.ProviderCredentialGrantChange{
		Contract: persistence.ProviderCredentialGrantContract, IsolationDomainID: domain, RevisionID: inv.target.RevisionID,
		ProviderProfile: "dataground_session_fixture", Purpose: persistence.ProviderCredentialPurposeAgentInference,
		Generation: 1, Operation: "activate", ActivatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour),
		ActorID: "fixture", ReasonDigest: policy.Digest[:], CorrelationID: identity.New("cor"),
	}

	t.Cleanup(func() {
		if _, err := inv.pool.Exec(context.Background(), "TRUNCATE invocation_authorization_decisions,offline_checkpoint_decisions,provider_credential_authorization_decisions,provider_credential_grant_events CASCADE"); err != nil {
			t.Error(err)
		}
	})
	f := invocationCheckpointFixture(t, inv)
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	route := authz.HostRoute{Source: identity.New("hst"), Destination: identity.New("hst"), WitnessKey: [32]byte(public)}
	hosted := func(host string) *persistence.OfflineCheckpointStore {
		t.Helper()
		permit := []byte("permit(principal,action,resource);")
		f.policy, err = authz.NewHostedCheckpointPolicy(f.target, "hosted", permit)
		if err != nil {
			t.Fatal(err)
		}
		grant, err := authz.NewHostRecoveryPolicy(f.target, "recover", permit)
		if err != nil {
			t.Fatal(err)
		}
		store, err := f.store(t, inv.pool).WithHostRecovery(route, host, func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return grant })
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	var atDecision func()
	digest := policy.Digest
	bind := func(host string, c persistence.OperationClaim, e persistence.EffectRecord) *persistence.OfflineCheckpointStore {
		t.Helper()
		bound, err := hosted(host).WithInvocationRecovery(c, e, f.target, func(context.Context, persistence.InvocationCheckpointPolicyStore, persistence.InvocationRuntimeTarget) ([32]byte, error) {
			if atDecision != nil {
				atDecision()
			}
			return digest, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return bound
	}
	src := bind(route.Source, inv.claim, inv.effect)
	token := []byte("owner")
	worker := reconcile.SyntheticRecoveryWorker{
		Scope:     reconcile.InvocationAuthorizationPolicyScope{IsolationDomainID: domain, ServiceID: inv.target.ServiceID, RevisionID: inv.target.RevisionID},
		Readiness: func(context.Context) error { return reconcile.ErrInvocationRuntimeExecutionNotReady },
	}
	vault, err := worker.Vault(hosted(route.Source), inv.claim, inv.effect, f.target)
	if err != nil {
		t.Fatal(err)
	}
	scope := codex.OfflineScope{IsolationDomainID: domain, SessionID: f.target.SessionID}
	if session, err := vault.StartWorkspaceRestore(ctx, scope, f.target.CheckpointID, token, unreachableLaunch{}); session != nil || !errors.Is(err, reconcile.ErrInvocationRuntimeExecutionNotReady) {
		t.Fatal("bypassed worker readiness", err)
	}

	if err := src.SaveWorkspaceCheckpoint(ctx, f.target, []byte("other"), prepareHosted); !errors.Is(err, authz.ErrDenied) {
		t.Fatal("substituted actor", err)
	}
	if err := src.SaveWorkspaceCheckpoint(ctx, f.target, token, prepareHosted); !errors.Is(err, persistence.ErrProviderCredentialUnauthorized) {
		t.Fatal("missing fixture grant", err)
	}
	if err := inv.repository.ChangeProviderCredentialGrant(ctx, grant); err != nil {
		t.Fatal(err)
	}
	digest[0] ^= 1
	if err := src.SaveWorkspaceCheckpoint(ctx, f.target, token, prepareHosted); !errors.Is(err, authz.ErrUnavailable) {
		t.Fatal("stale policy digest", err)
	}
	digest = policy.Digest
	wrong := inv.effect
	wrong.RequestDigest[0] ^= 1
	if err := bind(route.Source, inv.claim, wrong).SaveWorkspaceCheckpoint(ctx, f.target, token, prepareHosted); !errors.Is(err, persistence.ErrInvocationRuntimeAttemptConflict) {
		t.Fatal("substituted effect", err)
	}
	if err := src.SaveWorkspaceCheckpoint(ctx, f.target, token, prepareHosted); err != nil {
		t.Fatal(err)
	}
	original := f.target
	f.target.CheckpointID = identity.New("cpt")
	if err := bind(route.Source, inv.claim, inv.effect).SaveWorkspaceCheckpoint(ctx, f.target, token, prepareHosted); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("second checkpoint for reserved attempt", err)
	}
	f.target = original
	if files, id, err := hosted(route.Source).BeginWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); files != nil || id != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("ordinary vault opened worker checkpoint", err)
	}
	_, first, err := src.BeginWorkspaceStartup(ctx, f.target, token, verifyCheckpoint)
	if err != nil {
		t.Fatal(err)
	}
	f.fenceSource(t, src, first, route, key)
	if data, id, err := bind(route.Destination, inv.claim, inv.effect).RecoverHostStartup(ctx, f.target, token, verifyCheckpoint); data != nil || id != "" || !errors.Is(err, persistence.ErrLeaseLost) {
		t.Fatal("released without current replacement lease", err)
	}
	replace := func() persistence.OperationClaim {
		t.Helper()
		if _, err := inv.pool.Exec(ctx, `UPDATE invocation_execution_operations SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE isolation_domain_id=$1 AND id=$2`, domain, inv.claim.ID); err != nil {
			t.Fatal(err)
		}
		claim, err := inv.repository.ClaimNextInIsolationDomain(ctx, inv.claim.Kind, domain, identity.New("worker"), time.Minute)
		if err != nil || claim == nil {
			t.Fatal("replacement claim", err)
		}
		return *claim
	}
	dest := bind(route.Destination, replace(), inv.effect)
	// Lose the lease after both entry checks and the final authority read.
	// The replacement insertion and the archive release must both roll back.
	var next persistence.OperationClaim
	files, id, err := dest.RecoverHostStartup(ctx, f.target, token, func(ctx context.Context) ([32]byte, error) {
		atDecision = func() { next = replace() }
		return verifyCheckpoint(ctx)
	})
	if files != nil || id != "" || !errors.Is(err, persistence.ErrLeaseLost) {
		t.Fatal("lost lease released an archive", err)
	}
	atDecision = nil
	current := bind(route.Destination, next, inv.effect)
	files, id, err = current.RecoverHostStartup(ctx, f.target, token, verifyCheckpoint)
	if err != nil || string(files) != "synthetic archive" || id == "" {
		t.Fatal("replacement failed", err)
	}
	newer := bind(route.Destination, replace(), inv.effect)
	if data, err := current.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id); data != nil || !errors.Is(err, persistence.ErrLeaseLost) {
		t.Fatal("stale worker attached", err)
	}
	if pending, err := newer.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); err != nil || pending != id {
		t.Fatal("lost original launch", err)
	}
	revoked := grant
	revoked.Operation, revoked.Generation, revoked.CorrelationID = "revoke", 2, identity.New("cor")
	revoked.ActivatedAt, revoked.ExpiresAt = time.Time{}, time.Time{}
	if err := inv.repository.ChangeProviderCredentialGrant(ctx, revoked); err != nil {
		t.Fatal(err)
	}
	if data, err := newer.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id); data != nil || !errors.Is(err, persistence.ErrProviderCredentialUnauthorized) {
		t.Fatal("revocation allowed attachment", err)
	}
	grant.Generation, grant.CorrelationID = 3, identity.New("cor")
	if err := inv.repository.ChangeProviderCredentialGrant(ctx, grant); err != nil {
		t.Fatal(err)
	}
	if data, err := newer.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id); err != nil || string(data) != privateCheckpoint {
		t.Fatal("attachment failed", err)
	}
	attempt, err := inv.repository.GetInvocationRuntimeAttempt(ctx, domain, inv.claim.ID)
	if err != nil || attempt.Status != "reserved" || attempt.FencingToken != inv.claim.FencingToken {
		t.Fatal("recovery changed native turn authority", err)
	}
	var receipts int
	if err := inv.pool.QueryRow(ctx, `SELECT count(*) FROM offline_invocation_recovery WHERE isolation_domain_id=$1 AND operation_id=$2 AND effect_id=$3 AND fencing_token=$4`, domain, inv.claim.ID, inv.effect.EffectID, next.FencingToken).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatal("wrong recovery receipt count", err)
	}
	if _, err := inv.pool.Exec(ctx, "DELETE FROM offline_invocation_recovery"); err == nil {
		t.Fatal("mutable worker history")
	}
	db, err := persistence.OpenSQL(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(ctx, db, 100); err == nil || !strings.Contains(err.Error(), "cannot discard offline invocation recovery history") {
		t.Fatal("downgrade discarded worker history", err)
	}
	replacement := func() *persistence.OfflineCheckpointStore { return bind(route.Destination, replace(), inv.effect) }
	switch scenario {
	case "relocated", "relocated-pending":
		f.exerciseRelocation(t, inv, route, key, id, newer, replacement, scenario == "relocated")
		return
	case "recorded", "worker-only":
		f.exerciseRecordedTransfer(t, db, inv, route, id, newer, replacement, scenario == "worker-only")
		return
	case "transfer":
		f.exerciseTransfer(t, db, inv, route, id, newer, replacement)
		return
	}
	f.exerciseFollowup(t, db, newer, id, inv, revoked, grant, scenario == "expire")
}

func invocationCheckpointFixture(t *testing.T, inv *runtimeQuestionFixture) *checkpointFixture {
	t.Helper()
	domain := inv.claim.IsolationDomainID
	actor, err := authn.NewPrincipal(authn.PrincipalInput{
		ID: inv.claim.ActorID, Kind: authn.PrincipalHuman, Issuer: "test", Subject: inv.claim.ActorID,
		Audience: authn.APIAudience, IsolationDomains: []string{domain},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &checkpointFixture{
		pool:     inv.pool,
		target:   authz.CheckpointTarget{IsolationDomainID: domain, SessionID: identity.New("ses"), CheckpointID: identity.New("cpt")},
		accounts: steeringAccounts{"owner": actor, "other": steeringPrincipal(t, domain)},
	}
	rand.Read(f.key[:])
	return f
}

// An embedded nil launcher will panic if authorization ever reaches launch.
type unreachableLaunch struct{ codex.OfflineLauncher }
