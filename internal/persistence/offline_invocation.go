package persistence

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
)

type InvocationCheckpointPolicyStore interface {
	authz.InvocationDecisionRecorder
	GetActiveInvocationAuthorizationPolicy(context.Context, string, string, string) (InvocationAuthorizationPolicyRecord, error)
}

// InvocationCheckpointAuthority runs outside the checkpoint transaction so
// the worker can resolve current policy and durably audit the decision.
type InvocationCheckpointAuthority func(context.Context, InvocationCheckpointPolicyStore, InvocationRuntimeTarget) ([32]byte, error)

type checkpointWorker struct {
	claim     OperationClaim
	effect    EffectRecord
	target    authz.CheckpointTarget
	authorize InvocationCheckpointAuthority
}

// The original effect is stable across worker leases. Including it in the
// envelope prevents an ordinary hosted vault from opening a worker save.
type checkpointInvocation struct {
	OperationID string
	EffectID    string
}

func (s OfflineCheckpointStore) WithInvocationRecovery(
	claim OperationClaim, effect EffectRecord, target authz.CheckpointTarget, authorize InvocationCheckpointAuthority,
) (*OfflineCheckpointStore, error) {
	if !s.hosted() || s.worker != nil || !target.Valid() || target.IsolationDomainID != claim.IsolationDomainID ||
		!validInvocationRuntimeAttempt(claim, effect) || claim.Command != "invoke" || authorize == nil {
		return nil, authz.ErrInvalid
	}
	s.worker = &checkpointWorker{claim: claim, effect: effect, target: target, authorize: authorize}
	return &s, nil
}

type workerDecision struct {
	target InvocationRuntimeTarget
	digest [32]byte
}

func (w *checkpointWorker) check(ctx context.Context, repo *Repository, a checkpointAttempt) (workerDecision, error) {
	if a.target != w.target || a.actor.ID() != w.claim.ActorID || a.invocation == nil {
		return workerDecision{}, authz.ErrDenied
	}
	target, err := repo.GetClaimedInvocationRuntimeTarget(ctx, w.claim)
	if err != nil {
		return workerDecision{}, err
	}
	if target.InvocationID != w.claim.ResourceID || target.ActorID != w.claim.ActorID || target.CorrelationID != w.claim.CorrelationID {
		return workerDecision{}, authz.ErrDenied
	}
	digest, err := w.authorize(ctx, repo, target)
	return workerDecision{target: target, digest: digest}, err
}

// A policy withdrawal or entity refresh may have raced the audited read.
// Pin its effective digest and the fixture grant through the commit.
func (d workerDecision) lock(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	t := d.target
	if err := lockInvocationAuthorizationPolicyScope(ctx, tx, t.IsolationDomainID, t.ServiceID, t.RevisionID); err != nil {
		return time.Time{}, err
	}
	policy, err := getActiveInvocationAuthorizationPolicy(ctx, tx, t.IsolationDomainID, t.ServiceID, t.RevisionID)
	if err != nil {
		return time.Time{}, err
	}
	if !bytes.Equal(policy.PolicyDigest, d.digest[:]) {
		return time.Time{}, authz.ErrUnavailable
	}
	use := ProviderCredentialUse{
		Contract: ProviderCredentialAuthorizationContract, IsolationDomainID: t.IsolationDomainID, RevisionID: t.RevisionID, OperationID: t.OperationID,
		ProviderProfile: "dataground_session_fixture", Purpose: ProviderCredentialPurposeAgentInference,
		Phase: ProviderCredentialPhaseEffect, ActorID: t.ActorID, CorrelationID: t.CorrelationID,
	}
	if !use.Valid() {
		return time.Time{}, ErrProviderCredentialUnauthorized
	}
	return authorizeProviderCredentialUse(ctx, tx, use)
}

// Take the invocation lock after any wait for the checkpoint. A stale
// worker must roll back even a successfully decrypted archive or attachment.
func (w *checkpointWorker) lockReservation(ctx context.Context, tx pgx.Tx, destination bool) error {
	c := w.claim
	var sourceToken int64
	err := tx.QueryRow(ctx, `
        SELECT attempt.fencing_token
        FROM invocations i JOIN invocation_execution_operations op
          ON (op.isolation_domain_id,op.invocation_id)=(i.isolation_domain_id,i.id)
        JOIN invocation_runtime_attempts attempt ON (attempt.isolation_domain_id,attempt.operation_id)=(op.isolation_domain_id,op.id)
        JOIN external_effects effect ON (effect.isolation_domain_id,effect.effect_id)=(attempt.isolation_domain_id,attempt.effect_id)
        WHERE op.isolation_domain_id=$1 AND op.id=$2 AND i.id=$3 AND op.command='invoke'
          AND op.observed_state='running' AND op.state_machine_version=$4
          AND op.lease_owner=$5 AND op.lease_token=$6
          AND attempt.effect_id=$7 AND attempt.status='reserved'
          AND effect.attempt=$8 AND op.actor_id=$9 AND op.correlation_id=$10
        FOR UPDATE OF i,op,attempt,effect`, c.IsolationDomainID, c.ID, c.ResourceID, c.StateMachineVersion,
		c.LeaseOwner, c.FencingToken, w.effect.EffectID, w.effect.Attempt, c.ActorID, c.CorrelationID).Scan(&sourceToken)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if (!destination && sourceToken != c.FencingToken) || (destination && sourceToken >= c.FencingToken) {
		return ErrLeaseLost
	}
	return verifyInvocationRuntimeEffect(ctx, tx, w.effect)
}

func (w *checkpointWorker) record(ctx context.Context, tx pgx.Tx, a checkpointAttempt, destination bool, grantExpiry time.Time) (time.Time, error) {
	if err := w.lockReservation(ctx, tx, destination); err != nil {
		return time.Time{}, err
	}
	c := w.claim
	t := a.target
	result, err := tx.Exec(ctx, `
        INSERT INTO offline_invocation_recovery
        (isolation_domain_id,session_id,checkpoint_id,correlation_id,operation_id,effect_id,fencing_token,first_save)
        SELECT isolation_domain_id,session_id,checkpoint_id,$4,$5,$6,$7,correlation_id=$4
        FROM offline_checkpoints WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3
        ON CONFLICT DO NOTHING`, t.IsolationDomainID, t.SessionID, t.CheckpointID, a.correlation, c.ID, w.effect.EffectID, c.FencingToken)
	if err != nil {
		return time.Time{}, err
	}
	if result.RowsAffected() != 1 {
		return time.Time{}, ErrCheckpointUnavailable
	}
	if a.renewalOf != "" {
		if err := w.extendFollowup(ctx, tx, a, grantExpiry); err != nil {
			return time.Time{}, err
		}
	}
	// Translate the shortest database lifetime to a conservative local
	// deadline. Include query and commit latency in the worker's budget.
	start := time.Now()
	var remaining float64
	if err := tx.QueryRow(ctx, `
        SELECT extract(epoch FROM (least(op.lease_expires_at,op.deadline_at,c.expires_at,$3::timestamptz)-clock_timestamp()))::float8
        FROM invocation_execution_operations op JOIN offline_checkpoints c USING (isolation_domain_id)
        WHERE op.isolation_domain_id=$1 AND op.id=$2 AND c.session_id=$4 AND c.checkpoint_id=$5`,
		c.IsolationDomainID, c.ID, grantExpiry, t.SessionID, t.CheckpointID).Scan(&remaining); err != nil {
		return time.Time{}, err
	}
	if remaining <= 0 {
		return time.Time{}, ErrLeaseLost
	}
	return start.Add(time.Duration(remaining * float64(time.Second))), nil
}
