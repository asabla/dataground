package persistence

import (
	"context"
	"crypto/ed25519"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
)

// RecordFollowupFence is a database-authorized witness import. The operator
// supplies the reviewed target, original route and successor independently.
// A lease timeout alone is never evidence that a destination has stopped.
func (repo *Repository) RecordFollowupFence(ctx context.Context, t authz.FollowupTarget, original authz.HostRoute, replacement string, fence authz.OwnerFence, signature [ed25519.SignatureSize]byte) error {
	if ctx == nil || !repo.Configured() || !fence.VerifiedForFollowup(t, original, replacement, signature[:]) {
		return ErrCheckpointUnavailable
	}
	tx, err := repo.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Match the checkpoint, reservation and operation lock order used by
	// reconciliation. This serializes the last owner write and lease claim.
	if err := lockCheckpoint(ctx, tx, t.CheckpointTarget); err != nil {
		return err
	}
	r, err := lockReservedInput(ctx, tx, t, original, fence.Binding)
	if err != nil {
		return err
	}
	if r.launch != fence.AttemptID {
		return ErrCheckpointUnavailable
	}
	_, err = tx.Exec(ctx, `INSERT INTO offline_followup_fences
        (isolation_domain_id,session_id,checkpoint_id,reservation_id,contract,replacement_host,signature,last_fencing_token)
        SELECT $1,$2,$3,$4,$5,$6,$7,lease_token
        FROM invocation_execution_operations
        WHERE isolation_domain_id=$1 AND id=$8 AND lease_token >= $9
        FOR UPDATE
        ON CONFLICT DO NOTHING`, t.IsolationDomainID, t.SessionID, t.CheckpointID, r.id, authz.FollowupFenceContract, replacement, signature[:], r.operation, r.fence)
	if err != nil {
		return err
	}
	var same bool
	err = tx.QueryRow(ctx, `SELECT reservation_id=$4 AND replacement_host=$5 AND signature=$6
        FROM offline_followup_fences
        WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, r.id, replacement, signature[:]).Scan(&same)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCheckpointUnavailable
	}
	if err != nil {
		return err
	}
	if !same {
		return ErrCheckpointUnavailable
	}
	return tx.Commit(ctx)
}

// ReconcileRelocatedFollowup authorizes the new route. Only the reservation
// lookup uses the original route, reconstructed from immutable receipts.
func (s *OfflineCheckpointStore) ReconcileRelocatedFollowup(ctx context.Context, t authz.FollowupTarget, credential []byte, binding [32]byte) (string, error) {
	if binding == ([32]byte{}) {
		return "", authz.ErrInvalid
	}
	return s.reconcileReservedFollowup(ctx, t, credential, authz.RelocatedFollowupContract, func(ctx context.Context) ([32]byte, error) { return binding, ctx.Err() })
}

// The caller holds the checkpoint lock through the outcome and lease receipt.
// A committed fence excludes both old reconciliation paths, including retries.
func (f activeFollowup) lockReconciliation(ctx context.Context, tx pgx.Tx, binding [32]byte) (followupReservation, error) {
	t, route := f.target, f.store.route
	var source, lost, replacement string
	var signature []byte
	var last int64
	err := tx.QueryRow(ctx, `SELECT d.source_host,d.destination_host,h.replacement_host,h.signature,h.last_fencing_token
        FROM offline_followup_fences h
        JOIN offline_checkpoint_decisions d USING(isolation_domain_id,session_id,checkpoint_id)
        WHERE h.isolation_domain_id=$1 AND h.session_id=$2 AND h.checkpoint_id=$3
          AND d.correlation_id=h.reservation_id AND d.phase='effect'`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID).Scan(&source, &lost, &replacement, &signature, &last)
	if errors.Is(err, pgx.ErrNoRows) {
		if f.contract == authz.RelocatedFollowupContract {
			return followupReservation{}, ErrCheckpointUnavailable
		}
		return lockReservedInput(ctx, tx, t, route, binding)
	}
	if err != nil {
		return followupReservation{}, err
	}
	if f.contract != authz.RelocatedFollowupContract || route.Source != lost || route.Destination != replacement || f.store.worker.claim.FencingToken <= last {
		return followupReservation{}, ErrCheckpointUnavailable
	}
	original := authz.HostRoute{Source: source, Destination: lost, WitnessKey: route.WitnessKey}
	r, err := lockReservedInput(ctx, tx, t, original, binding)
	if err != nil {
		return followupReservation{}, err
	}
	fence := authz.OwnerFence{Target: t.CheckpointTarget, AttemptID: r.launch, Binding: binding}
	if !fence.VerifiedForFollowup(t, original, replacement, signature) {
		return followupReservation{}, ErrCheckpointUnavailable
	}
	return r, nil
}
