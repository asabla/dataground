package persistence

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func (s OfflineCheckpointStore) WithFollowupReconciliationPolicy(resolve CurrentFollowupPolicy) (*OfflineCheckpointStore, error) {
	if !s.destination() || resolve == nil {
		return nil, authz.ErrInvalid
	}
	s.reconcileFollowup = resolve
	return &s, nil
}

type followupReservation struct {
	id, launch, actor, kind, operation, effect string
	fence                                      int64
}

// The reservation lock orders transfer, owner import and the original
// worker's last receipt. Read outcomes only after obtaining this lock.
func lockReservedInput(ctx context.Context, tx pgx.Tx, t authz.FollowupTarget, route authz.HostRoute, binding [32]byte) (followupReservation, error) {
	var r followupReservation
	err := tx.QueryRow(ctx, `
        SELECT r.correlation_id,l.correlation_id,a.actor_id,a.actor_kind,w.operation_id,w.effect_id,w.fencing_token
        FROM offline_followup_reservations r
        JOIN offline_followup_decisions d USING(isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        JOIN offline_checkpoint_decisions a USING(isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        JOIN offline_invocation_recovery w USING(isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        JOIN offline_owner_replacements l USING(isolation_domain_id,session_id,checkpoint_id)
        JOIN offline_checkpoint_consumptions c USING(isolation_domain_id,session_id,checkpoint_id)
        WHERE r.isolation_domain_id=$1 AND r.session_id=$2 AND r.checkpoint_id=$3
          AND r.turn_id=$4 AND d.turn_id=$4 AND d.prompt_digest=$5 AND d.outcome='allowed' AND d.contract=$6
          AND a.source_host=$7 AND a.destination_host=$8 AND a.local_host=$8 AND a.outcome='allowed'
          AND c.host_witness=$9 AND c.host_binding=$10
        FOR UPDATE OF r`, t.IsolationDomainID, t.SessionID, t.CheckpointID, t.TurnID, t.PromptDigest[:], authz.FollowupContract,
		route.Source, route.Destination, route.WitnessKey[:], binding[:]).Scan(&r.id, &r.launch, &r.actor, &r.kind, &r.operation, &r.effect, &r.fence)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrCheckpointUnavailable
	}
	return r, err
}

// RecordFollowupObservation is a database-authorized import for the trusted
// process owner only. Workers cannot supply an outcome to ReconcileFollowup.
func (repo *Repository) RecordFollowupObservation(ctx context.Context, t authz.FollowupTarget, route authz.HostRoute, o dgruntime.FollowupObservation) error {
	if ctx == nil || !repo.Configured() || !t.Valid() || !route.Valid() || !o.Valid() {
		return authz.ErrInvalid
	}
	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	r, err := lockReservedInput(ctx, tx, t, route, o.Binding)
	if err != nil {
		return err
	}
	if r.launch != o.LaunchID {
		return ErrCheckpointUnavailable
	}
	_, err = tx.Exec(ctx, `
        INSERT INTO offline_followup_observations
            (isolation_domain_id,session_id,checkpoint_id,reservation_id,launch_id,evidence_digest,status)
        SELECT $1,$2,$3,$4,$5,$6,$7 WHERE NOT EXISTS (
            SELECT 1 FROM offline_followup_outcomes WHERE isolation_domain_id=$1 AND session_id=$2
              AND checkpoint_id=$3 AND status<>$7)
        AND NOT EXISTS (SELECT 1 FROM offline_followup_fences
            WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3)
        ON CONFLICT DO NOTHING`, t.IsolationDomainID, t.SessionID, t.CheckpointID, r.id, r.launch, o.EvidenceDigest[:], o.Status)
	if err != nil {
		return err
	}
	var same bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM offline_followup_observations
        WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3
          AND reservation_id=$4 AND launch_id=$5 AND evidence_digest=$6 AND status=$7)`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, r.id, r.launch, o.EvidenceDigest[:], o.Status).Scan(&same)
	if err != nil {
		return err
	}
	if !same {
		return ErrCheckpointUnavailable
	}
	return tx.Commit(ctx)
}

// ReconcileFollowup transfers only the right to reconcile one reservation.
// Pending means no confirmed terminal evidence. A retry never releases input,
// checkpoint metadata, native transport or a new turn permit.
func (s *OfflineCheckpointStore) ReconcileFollowup(ctx context.Context, t authz.FollowupTarget, credential []byte, verify func(context.Context) ([32]byte, error)) (string, error) {
	return s.reconcileReservedFollowup(ctx, t, credential, authz.FollowupReconciliationContract, verify)
}

// ReconcileRecordedFollowup uses the historical binding only for an exact
// reservation match. It cannot verify current files or issue a turn permit.
func (s *OfflineCheckpointStore) ReconcileRecordedFollowup(ctx context.Context, t authz.FollowupTarget, credential []byte, binding [32]byte) (string, error) {
	if binding == ([32]byte{}) {
		return "", authz.ErrInvalid
	}
	return s.reconcileReservedFollowup(ctx, t, credential, authz.RecordedFollowupContract, func(ctx context.Context) ([32]byte, error) { return binding, ctx.Err() })
}

func (s *OfflineCheckpointStore) reconcileReservedFollowup(ctx context.Context, t authz.FollowupTarget, credential []byte, contract string, verify func(context.Context) ([32]byte, error)) (string, error) {
	if !s.InvocationRecoveryBound() || !s.destination() || s.reconcileFollowup == nil || !t.Valid() || verify == nil {
		return "", authz.ErrInvalid
	}
	restore, err := s.enter(ctx, t.CheckpointTarget, credential, s.restoreAction())
	if err != nil {
		return "", err
	}
	recovery, err := s.enterRecovery(ctx, restore, credential)
	if err != nil {
		return "", err
	}
	f := activeFollowup{store: s, target: t, restore: restore, recovery: recovery, verify: verify, contract: contract}
	var status string
	_, _, err = f.authorize(ctx, func(tx pgx.Tx, binding [32]byte) error {
		r, err := f.lockReconciliation(ctx, tx, binding)
		if err != nil {
			return err
		}
		if r.actor != restore.actor.ID() || r.kind != string(restore.actor.Kind()) || r.operation != s.worker.claim.ID ||
			r.effect != s.worker.effect.EffectID || r.fence >= s.worker.claim.FencingToken {
			return ErrCheckpointUnavailable
		}
		status, err = f.reconcile(ctx, tx, r)
		return err
	})
	if err != nil {
		return "", err
	}
	return status, nil
}

func (f activeFollowup) reconcile(ctx context.Context, tx pgx.Tx, r followupReservation) (string, error) {
	t, id := f.target, r.id
	var status string
	// An older worker may have written a receipt without an independent
	// observation. Never release that receipt on the evidence-only path.
	var confirmed bool
	err := tx.QueryRow(ctx, `SELECT o.status, COALESCE(e.reservation_id=$4 AND e.launch_id=$5,false)
        FROM offline_followup_outcomes o
        LEFT JOIN offline_followup_observations e USING(isolation_domain_id,session_id,checkpoint_id,status)
        WHERE o.isolation_domain_id=$1 AND o.session_id=$2 AND o.checkpoint_id=$3
          AND o.correlation_id=$4`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, id, r.launch).Scan(&status, &confirmed)
	if err == nil && f.contract != authz.FollowupReconciliationContract && !confirmed {
		return "pending", nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return status, err
	}
	token := f.store.worker.claim.FencingToken
	_, err = tx.Exec(ctx, `INSERT INTO offline_followup_transfers
        (isolation_domain_id,session_id,checkpoint_id,reservation_id,correlation_id,fencing_token)
        VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (isolation_domain_id,session_id,checkpoint_id,fencing_token) DO NOTHING`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, id, f.restore.correlation, token)
	if err != nil {
		return "", err
	}
	err = tx.QueryRow(ctx, `
        INSERT INTO offline_followup_outcomes
            (isolation_domain_id,session_id,checkpoint_id,correlation_id,status,transfer_id)
        SELECT x.isolation_domain_id,x.session_id,x.checkpoint_id,x.reservation_id,o.status,x.correlation_id
        FROM offline_followup_transfers x
        JOIN offline_followup_observations o USING(isolation_domain_id,session_id,checkpoint_id,reservation_id)
        WHERE x.isolation_domain_id=$1 AND x.session_id=$2 AND x.checkpoint_id=$3
          AND x.reservation_id=$4 AND x.fencing_token=$5 AND o.launch_id=$6
        RETURNING status`, t.IsolationDomainID, t.SessionID, t.CheckpointID, id, token, r.launch).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "pending", nil
	}
	return status, err
}
