package codex_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	"github.com/asabla/dataground/internal/reconcile"
	dgruntime "github.com/asabla/dataground/internal/runtime"
	"github.com/asabla/dataground/internal/runtime/codex"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Each run has an independent domain, even when both binaries share the
// disposable database. Reference admission may advance only this fixture.
type fixtureAdmissionStore struct {
	*persistence.Repository
	scope reconcile.InvocationAuthorizationPolicyScope
}

func (s fixtureAdmissionStore) ClaimNext(ctx context.Context, kind, owner string, duration time.Duration) (*persistence.OperationClaim, error) {
	return s.ClaimNextForServiceRevision(ctx, kind, s.scope.IsolationDomainID, s.scope.ServiceID, s.scope.RevisionID, owner, duration)
}

type fixtureInvocation struct {
	Scope  reconcile.InvocationAuthorizationPolicyScope
	Claim  persistence.OperationClaim
	Effect persistence.EffectRecord
}

func (f supervisorFixture) claimRecovery(t *testing.T, ctx context.Context, url string, workerLost bool) fixtureInvocation {
	t.Helper()
	pool, err := persistence.OpenPool(ctx, url)
	if err != nil {
		t.Fatal("open fixture database")
	}
	defer pool.Close()
	scope := reconcile.InvocationAuthorizationPolicyScope{
		IsolationDomainID: f.Scope.IsolationDomainID, ServiceID: identity.Derived("svc", f.Scope.SessionID), RevisionID: identity.Derived("rev", f.Scope.SessionID),
	}
	store := fixtureAdmissionStore{persistence.NewRepository(pool), scope}
	source := f.Host == f.Route.Source
	if source {
		store.admit(t, ctx, pool)
	} else {
		// The parent has verified the prior container or worker exited.
		prior := f.Route.Source
		if workerLost {
			prior = f.Host
		}
		result, err := pool.Exec(ctx, `UPDATE invocation_execution_operations SET lease_expires_at=clock_timestamp()-interval '1 second'
 WHERE isolation_domain_id=$1 AND lease_owner=$2 AND observed_state='running'`, scope.IsolationDomainID, prior)
		if err != nil || result.RowsAffected() != 1 {
			t.Fatal("missing prior lease", err)
		}
	}
	leaseOwner := f.Host
	if workerLost {
		leaseOwner = identity.New("worker")
	}
	claim, err := store.ClaimNext(ctx, persistence.OperationKindInvocation, leaseOwner, 3*time.Minute)
	if err != nil || claim == nil {
		t.Fatal("missing runtime claim", err)
	}
	effect, err := store.PrepareEffect(ctx, *claim, "run-invocation", sha256.Sum256([]byte(scope.IsolationDomainID+":"+claim.ID+":run-invocation")))
	if err != nil {
		t.Fatal(err)
	}
	if source {
		if _, err := store.BeginInvocationRuntimeAttempt(ctx, *claim, effect); err != nil {
			t.Fatal(err)
		}
	}
	return fixtureInvocation{Scope: scope, Claim: *claim, Effect: effect}
}

func (s fixtureAdmissionStore) admit(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	scope := s.scope
	key := func(name string) persistence.Idempotency {
		return persistence.Idempotency{
			IsolationDomainID: scope.IsolationDomainID, Method: http.MethodPost, Path: "/fixture/" + name,
			Key: "fixture-" + name, RequestDigest: sha256.Sum256([]byte(name)),
		}
	}
	if _, err := s.CreateService(ctx, key("service"), persistence.CreateServiceInput{
		ID: scope.ServiceID, Name: "fixture", ActorID: "synthetic_owner", CorrelationID: identity.New("cor"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRevision(ctx, key("revision"), persistence.CreateRevisionInput{
		ID: scope.RevisionID, ServiceID: scope.ServiceID, RuntimeProfile: reconcile.CodexAppServerRuntimeProfileV1,
		ActorID: "synthetic_owner", CorrelationID: identity.New("cor"), RequiredCapabilities: []string{"tool"},
	}); err != nil {
		t.Fatal(err)
	}
	// Publication is a fixture prerequisite, not part of this qualification.
	if _, err := pool.Exec(ctx, `UPDATE service_revisions SET state='published' WHERE isolation_domain_id=$1 AND id=$2`, scope.IsolationDomainID, scope.RevisionID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignAlias(ctx, key("alias"), persistence.AssignAliasInput{
		ID: identity.New("als"), ServiceID: scope.ServiceID, Name: "stable", RevisionID: scope.RevisionID,
		ActorID: "synthetic_owner", CorrelationID: identity.New("cor"),
	}); err != nil {
		t.Fatal(err)
	}
	s.installGrants(t, ctx)
	dispatch := &persistence.InvocationDispatchTarget{
		IsolationDomainID: scope.IsolationDomainID, ServiceID: scope.ServiceID,
		RevisionID: scope.RevisionID, RuntimeProfile: reconcile.CodexAppServerRuntimeProfileV1,
	}
	if _, err := s.AcceptInvocation(ctx, key("invoke"), persistence.AcceptInvocationInput{
		ID: identity.New("inv"), ServiceID: scope.ServiceID, Alias: "stable", DispatchTarget: dispatch,
		ActorID: "synthetic_owner", CorrelationID: identity.New("cor"), Deadline: time.Now().Add(5 * time.Minute),
		Input: map[string]any{"prompt": "Synthetic turn one"},
	}); err != nil {
		t.Fatal(err)
	}
	worker := reconcile.New(s, reconcile.NewReferenceDriver(pool), "fixture-admission")
	for range 2 {
		if ran, err := worker.RunOne(ctx, persistence.OperationKindInvocation); err != nil || !ran {
			t.Fatal("fixture admission", err)
		}
	}
}

func (s fixtureAdmissionStore) installGrants(t *testing.T, ctx context.Context) {
	t.Helper()
	p, err := reconcile.NewInvocationAuthorizationPolicy(s.scope, "synthetic", reconcile.CanonicalInvocationCedarSchema(), []byte(`permit(principal,action == DataGround::Action::"run",resource)
 when { context.runtime.approvalMode == "locked" && context.runtime.sandboxMode == "read-only" };`))
	if err != nil {
		t.Fatal(err)
	}
	reason := sha256.Sum256([]byte("disposable synthetic recovery"))
	if err := s.InstallInvocationAuthorizationPolicy(ctx, persistence.InvocationAuthorizationPolicyRecord{
		Contract: p.Contract, IsolationDomainID: p.IsolationDomainID, ServiceID: p.ServiceID, RevisionID: p.RevisionID,
		PolicySetID: p.PolicySetID, PolicyDigest: p.Digest[:], Schema: p.Schema, Policies: p.Policies,
		InstalledBy: "fixture", InstallationCorrelationID: identity.New("cor"), ReasonDigest: reason[:],
	}); err != nil {
		t.Fatal(err)
	}
	changeFixtureGrant(t, ctx, s.Repository, p.IsolationDomainID, p.RevisionID, 1, "activate")
}

func changeFixtureGrant(t *testing.T, ctx context.Context, repo *persistence.Repository, domain, revision string, generation int64, operation string) {
	t.Helper()
	reason := sha256.Sum256([]byte("disposable synthetic recovery"))
	change := persistence.ProviderCredentialGrantChange{
		Contract: persistence.ProviderCredentialGrantContract, IsolationDomainID: domain, RevisionID: revision,
		ProviderProfile: "dataground_session_fixture", Purpose: persistence.ProviderCredentialPurposeAgentInference,
		Generation: generation, Operation: operation, ActorID: "fixture", ReasonDigest: reason[:], CorrelationID: identity.New("cor"),
	}
	if operation == "activate" {
		now := time.Now().UTC().Truncate(time.Microsecond)
		change.ActivatedAt, change.ExpiresAt = now.Add(-time.Minute), now.Add(5*time.Minute)
	}
	if err := repo.ChangeProviderCredentialGrant(ctx, change); err != nil {
		t.Fatal(err)
	}
}

const reviewedPrompt = "Synthetic turn two"

func (f supervisorFixture) followupTarget(t *testing.T) authz.FollowupTarget {
	t.Helper()
	target, err := authz.NewFollowupTarget(f.target(), identity.Derived("trn", f.CheckpointID), reviewedPrompt)
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func (f supervisorFixture) reviewFollowup(t *testing.T) persistence.CurrentFollowupPolicy {
	t.Helper()
	policy, err := authz.NewFollowupPolicy(f.followupTarget(t), "fixture-turn", []byte(`permit(principal == DataGround::User::"synthetic_owner",action == DataGround::Action::"continueRecoveredSession",resource) when {context.hostID==context.destinationHostID};`))
	if err != nil {
		t.Fatal(err)
	}
	return func(context.Context, authz.CheckpointTarget, string) *authz.FollowupPolicy { return policy }
}

// Hold delivery of the genuine terminal notification until PostgreSQL
// confirms the supervisor renewed this reservation on the attaching lease.
func (f supervisorFixture) waitForRenewal(ctx context.Context, pool *pgxpool.Pool) bool {
	wait, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-wait.Done():
			return false
		case <-tick.C:
			var renewed bool
			err := pool.QueryRow(wait, `SELECT EXISTS(
    SELECT 1 FROM offline_followup_renewals n
    JOIN offline_invocation_recovery w USING(isolation_domain_id,session_id,checkpoint_id,correlation_id)
    WHERE n.isolation_domain_id=$1 AND n.session_id=$2 AND n.checkpoint_id=$3 AND w.fencing_token=$4)`,
				f.Scope.IsolationDomainID, f.Scope.SessionID, f.CheckpointID, f.Invocation.Claim.FencingToken).Scan(&renewed)
			if err != nil || renewed {
				return err == nil && renewed
			}
		}
	}
}

func (f supervisorFixture) runFollowup(t *testing.T, ctx context.Context, pool *pgxpool.Pool, session *codex.OfflineSession) {
	t.Helper()
	id := identity.Derived("trn", f.CheckpointID)
	if turn, err := session.StartTurn(ctx, dgruntime.StartRequest{Prompt: reviewedPrompt, Model: "gpt-5.4", WorkingDir: f.Scope.WorkingDir}); turn != nil || !errors.Is(err, codex.ErrCheckpoint) {
		t.Fatal("ordinary turn on recovered session", err)
	}
	if turn, err := session.StartFollowup(ctx, id, reviewedPrompt+".", f.Credential[:]); turn != nil || !errors.Is(err, authz.ErrUnavailable) {
		t.Fatal("unreviewed follow-up", err)
	}
	turn, err := session.StartFollowup(ctx, id, reviewedPrompt, f.Credential[:])
	if err != nil {
		t.Fatal("start reviewed follow-up", err)
	}
	if _, ok := turn.(dgruntime.SteeringTurn); ok {
		t.Fatal("steering exposed on reviewed turn")
	}
	observeNativeSessionTurn(t, ctx, turn)
	if retry, err := session.StartFollowup(ctx, id, reviewedPrompt, f.Credential[:]); retry != nil || !errors.Is(err, codex.ErrCheckpoint) {
		t.Fatal("replayed follow-up", err)
	}
	var status string
	err = pool.QueryRow(ctx, `SELECT o.status FROM offline_followup_reservations r
 JOIN offline_followup_outcomes o USING(isolation_domain_id,session_id,checkpoint_id,correlation_id)
 WHERE r.isolation_domain_id=$1 AND r.session_id=$2 AND r.checkpoint_id=$3 AND r.turn_id=$4`, f.Scope.IsolationDomainID, f.Scope.SessionID, f.CheckpointID, id).Scan(&status)
	if err != nil || status != "completed" {
		t.Fatal("missing follow-up completion", err)
	}
	var checks int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM offline_followup_decisions d
  JOIN offline_invocation_recovery w USING(isolation_domain_id,session_id,checkpoint_id,correlation_id)
  LEFT JOIN offline_followup_renewals n USING(isolation_domain_id,session_id,checkpoint_id,correlation_id)
  WHERE n.correlation_id IS NULL AND d.isolation_domain_id=$1 AND d.session_id=$2 AND d.checkpoint_id=$3 AND d.turn_id=$4
    AND d.phase='effect' AND d.outcome='allowed' AND w.fencing_token=$5`,
		f.Scope.IsolationDomainID, f.Scope.SessionID, f.CheckpointID, id, f.Invocation.Claim.FencingToken).Scan(&checks)
	if err != nil || checks < 2 {
		t.Fatal("missing authorized follow-up recheck", err)
	}
	attempt, err := persistence.NewRepository(pool).GetInvocationRuntimeAttempt(ctx, f.Scope.IsolationDomainID, f.Invocation.Claim.ID)
	if err != nil || attempt.Status != "reserved" {
		t.Fatal("changed original invocation", err)
	}
}

func (f supervisorFixture) assertReconciliation(t *testing.T, ctx context.Context, pool *pgxpool.Pool, vault *codex.OfflineVault, mode string, transferToken int64) {
	t.Helper()
	want := "pending"
	if mode == "reconciled" {
		want = "completed"
	}
	target := f.followupTarget(t)
	read, contract := vault.ReconcileFollowup, authz.FollowupReconciliationContract
	if f.RecordedOnly {
		if status, err := read(ctx, f.Scope, target, f.Credential[:]); status != "" || !errors.Is(err, codex.ErrCheckpoint) {
			t.Fatal("workspace verification silently fell back", err)
		}
		read, contract = vault.ReconcileRecordedFollowup, authz.RecordedFollowupContract
		if f.PriorRoute.Valid() {
			if status, err := read(ctx, f.Scope, target, f.Credential[:]); status != "" || !errors.Is(err, authz.ErrUnavailable) {
				t.Fatal("relocation grant authorized same-host read", err)
			}
			read, contract = vault.ReconcileRelocatedFollowup, authz.RelocatedFollowupContract
		}
		changed := f.Scope
		changed.WorkspaceDigest[0] ^= 1
		if status, err := read(ctx, changed, target, f.Credential[:]); status != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
			t.Fatal("accepted a different historical scope", err)
		}
	}
	status, err := read(ctx, f.Scope, target, f.Credential[:])
	if err != nil || status != want {
		t.Fatal("wrong reconciliation result", status, err)
	}
	var transfers, outcomes int
	err = pool.QueryRow(ctx, `SELECT count(*),count(o.status)
        FROM offline_followup_transfers x
        JOIN offline_followup_decisions d USING(isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        JOIN offline_checkpoint_decisions a USING(isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        LEFT JOIN offline_followup_outcomes o ON (o.isolation_domain_id,o.session_id,o.checkpoint_id,o.transfer_id)
            =(x.isolation_domain_id,x.session_id,x.checkpoint_id,x.correlation_id)
        WHERE x.isolation_domain_id=$1 AND x.session_id=$2 AND x.checkpoint_id=$3 AND x.fencing_token=$4
          AND d.contract=$5 AND d.outcome='allowed' AND a.source_host=$6 AND a.destination_host=$7 AND a.local_host=$7`,
		f.Scope.IsolationDomainID, f.Scope.SessionID, f.CheckpointID, transferToken, contract, f.Route.Source, f.Host).Scan(&transfers, &outcomes)
	if err != nil || transfers != 1 || mode == "pending" && outcomes != 0 || mode == "reconciled" && outcomes != 1 {
		t.Fatal("invalid transfer history", err)
	}
	attempt, err := persistence.NewRepository(pool).GetInvocationRuntimeAttempt(ctx, f.Scope.IsolationDomainID, f.Invocation.Claim.ID)
	if err != nil || attempt.Status != "reserved" {
		t.Fatal("changed original invocation", err)
	}
}
