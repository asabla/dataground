package persistence

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

// The resolver selects a separately reviewed turn by platform identity.
// It never receives the submitted prompt or its digest.
type CurrentFollowupPolicy func(context.Context, authz.CheckpointTarget, string) *authz.FollowupPolicy

func (s OfflineCheckpointStore) WithFollowupPolicy(resolve CurrentFollowupPolicy) (*OfflineCheckpointStore, error) {
	if !s.destination() || resolve == nil {
		return nil, authz.ErrInvalid
	}
	s.followup = resolve
	return &s, nil
}

func (s *OfflineCheckpointStore) InvocationRecoveryBound() bool { return s != nil && s.worker != nil }

// ReserveFollowup authorizes exactly one new input on the attached launch.
// A lost commit reply leaves the unique reservation in place.
func (s *OfflineCheckpointStore) ReserveFollowup(ctx context.Context, t authz.FollowupTarget, launch string, credential []byte, verify func(context.Context) ([32]byte, error)) (dgruntime.FollowupPermit, error) {
	var zero dgruntime.FollowupPermit
	if !s.InvocationRecoveryBound() || !s.destination() || s.followup == nil || !t.Valid() || launch == "" || verify == nil {
		return zero, authz.ErrInvalid
	}
	restore, err := s.enter(ctx, t.CheckpointTarget, credential, s.restoreAction())
	if err != nil {
		return zero, err
	}
	recovery, err := s.enterRecovery(ctx, restore, credential)
	if err != nil {
		return zero, err
	}
	active := activeFollowup{contract: authz.FollowupContract, store: s, target: t, restore: restore, recovery: recovery, verify: verify}
	binding, deadline, err := active.authorize(ctx, func(tx pgx.Tx, binding [32]byte) error {
		return s.reserveAttachedTurn(ctx, tx, restore, t.TurnID, launch, binding)
	})
	if err != nil {
		return zero, err
	}
	active.binding = binding
	return dgruntime.FollowupPermit{
		Deadline: deadline, Renew: active.renew, Check: active.check,
		Record: func(ctx context.Context, status string) error {
			return s.repo.recordFollowup(ctx, t.CheckpointTarget, restore.correlation, status)
		},
	}, nil
}

// Keep the authenticated fixture identity and reservation scope without
// retaining the submitted credential or prompt. Rechecks use value copies
// so concurrent observations cannot change the original audit correlation.
type activeFollowup struct {
	contract          string
	store             *OfflineCheckpointStore
	target            authz.FollowupTarget
	restore, recovery checkpointAttempt
	verify            func(context.Context) ([32]byte, error)
	binding           [32]byte
}

func (f activeFollowup) renew(ctx context.Context) (time.Time, error) {
	f.restore.renewalOf = f.restore.correlation
	return f.recheck(ctx)
}

func (f activeFollowup) check(ctx context.Context) error {
	_, err := f.recheck(ctx)
	return err
}

func (f activeFollowup) recheck(ctx context.Context) (time.Time, error) {
	if ctx == nil {
		return time.Time{}, authz.ErrInvalid
	}
	reservation := f.restore.correlation
	f.restore.correlation = identity.New("cor")
	f.recovery.correlation = identity.New("cor")
	for _, attempt := range []checkpointAttempt{f.restore, f.recovery} {
		if err := f.store.authorize(ctx, attempt, authz.CheckpointEntry, nil); err != nil {
			return time.Time{}, err
		}
	}
	_, limit, err := f.authorize(ctx, func(tx pgx.Tx, current [32]byte) error {
		if current != f.binding {
			return ErrCheckpointUnavailable
		}
		return lockActiveFollowup(ctx, tx, f.target, reservation)
	})
	if err != nil {
		return time.Time{}, err
	}
	if !time.Now().Before(limit) {
		return time.Time{}, ErrLeaseLost
	}
	return limit, nil
}

func (f activeFollowup) authorize(ctx context.Context, apply func(pgx.Tx, [32]byte) error) ([32]byte, time.Time, error) {
	s := f.store
	if err := f.decide(ctx, s.repo.pool, authz.CheckpointEntry); err != nil {
		return [32]byte{}, time.Time{}, err
	}
	binding, err := f.verify(ctx)
	if err != nil {
		return [32]byte{}, time.Time{}, err
	}
	deadline, err := s.authorizeBounded(ctx, f.restore, authz.CheckpointEffect, func(tx pgx.Tx) error {
		if err := s.decide(ctx, tx, f.recovery, authz.CheckpointEffect); err != nil {
			return err
		}
		if err := f.decide(ctx, tx, authz.CheckpointEffect); err != nil {
			return err
		}
		return apply(tx, binding)
	})
	return binding, deadline, err
}

type followupAuditWriter interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func (f activeFollowup) decide(ctx context.Context, q followupAuditWriter, phase authz.CheckpointPhase) error {
	a, t := f.restore, f.target
	resolve, decide := f.store.followup, (*authz.FollowupPolicy).Decide
	switch f.contract {
	case authz.FollowupContract:
	case authz.FollowupReconciliationContract:
		resolve, decide = f.store.reconcileFollowup, (*authz.FollowupPolicy).DecideReconciliation
	case authz.RelocatedFollowupContract:
		resolve, decide = f.store.reconcileFollowup, (*authz.FollowupPolicy).DecideRelocatedReconciliation
	case authz.RecordedFollowupContract:
		resolve, decide = f.store.reconcileFollowup, (*authz.FollowupPolicy).DecideRecordedReconciliation
	default:
		return authz.ErrInvalid
	}
	policy := resolve(ctx, a.target, t.TurnID)
	outcome, descriptor := decide(policy, ctx, a.actor, t, phase, a.route, a.localHost)
	_, err := q.Exec(ctx, `INSERT INTO offline_followup_decisions
        (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase,turn_id,prompt_digest,contract,policy_set_id,policy_digest,outcome)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,nullif($9,''),nullif($10,''),$11)`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, a.correlation, phase, t.TurnID, t.PromptDigest[:], f.contract, descriptor.PolicySetID, descriptor.Digest, outcome)
	if err != nil {
		return err
	}
	return checkpointDecisionError(outcome)
}

func (s *OfflineCheckpointStore) reserveAttachedTurn(ctx context.Context, tx pgx.Tx, a checkpointAttempt, turnID, launch string, binding [32]byte) error {
	t, w := a.target, s.worker
	// The attaching lease may differ from the one which launched the process.
	// Only the lease that actually took the unused transport may send input.
	result, err := tx.Exec(ctx, `INSERT INTO offline_followup_reservations
        (isolation_domain_id,session_id,checkpoint_id,correlation_id,turn_id)
        SELECT a.isolation_domain_id,a.session_id,a.checkpoint_id,$4,$5
        FROM offline_checkpoint_attachments a
        JOIN offline_invocation_recovery w USING(isolation_domain_id,session_id,checkpoint_id,correlation_id)
        JOIN offline_checkpoint_decisions d ON (d.isolation_domain_id,d.session_id,d.checkpoint_id,d.correlation_id,d.phase)
          =(a.isolation_domain_id,a.session_id,a.checkpoint_id,a.correlation_id,a.phase)
        JOIN offline_owner_replacements r ON (r.isolation_domain_id,r.session_id,r.checkpoint_id)=(a.isolation_domain_id,a.session_id,a.checkpoint_id)
        JOIN offline_checkpoint_consumptions c ON (c.isolation_domain_id,c.session_id,c.checkpoint_id)=(a.isolation_domain_id,a.session_id,a.checkpoint_id)
        WHERE a.isolation_domain_id=$1 AND a.session_id=$2 AND a.checkpoint_id=$3
          AND r.correlation_id=$6 AND c.host_binding=$7 AND c.host_witness=$8
          AND w.operation_id=$9 AND w.effect_id=$10 AND w.fencing_token=$11
          AND d.actor_id=$12 AND d.actor_kind=$13 AND d.outcome='allowed'
          AND d.source_host=$14 AND d.destination_host=$15 AND d.local_host=$15
        ON CONFLICT DO NOTHING`, t.IsolationDomainID, t.SessionID, t.CheckpointID, a.correlation, turnID, launch, binding[:], a.route.WitnessKey[:],
		w.claim.ID, w.effect.EffectID, w.claim.FencingToken, a.actor.ID(), a.actor.Kind(), a.route.Source, a.route.Destination)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrCheckpointUnavailable
	}
	return nil
}

// Historical observation only. Lease loss must never turn a confirmed native
// interruption into permission to reissue input or complete the invocation.
func (r *Repository) recordFollowup(ctx context.Context, t authz.CheckpointTarget, id, status string) error {
	if ctx == nil || (status != "completed" && status != "interrupted" && status != "failed") {
		return authz.ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT 1 FROM offline_followup_reservations
        WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3 AND correlation_id=$4
        FOR UPDATE`, t.IsolationDomainID, t.SessionID, t.CheckpointID, id); err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `INSERT INTO offline_followup_outcomes
        (isolation_domain_id,session_id,checkpoint_id,correlation_id,status)
        SELECT $1,$2,$3,$4,$5 WHERE NOT EXISTS (
            SELECT 1 FROM offline_followup_transfers
            WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3)
        AND NOT EXISTS (
            SELECT 1 FROM offline_followup_fences
            WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3)
        AND NOT EXISTS (
            SELECT 1 FROM offline_followup_observations
            WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3 AND status<>$5)
        ON CONFLICT DO NOTHING`, t.IsolationDomainID, t.SessionID, t.CheckpointID, id, status)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 1 {
		return tx.Commit(ctx)
	}
	var same bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM offline_followup_outcomes WHERE isolation_domain_id=$1
        AND session_id=$2 AND checkpoint_id=$3 AND correlation_id=$4 AND status=$5 AND transfer_id IS NULL)`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, id, status).Scan(&same)
	if err != nil {
		return err
	}
	if !same {
		return ErrCheckpointUnavailable
	}
	return nil
}
