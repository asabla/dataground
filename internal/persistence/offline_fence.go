package persistence

import (
	"context"
	"crypto/ed25519"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
)

// RecordOfflineOwnerFence is a database-authorized witness import. The
// operator pins the expected target and public key independently of the
// signed observation. No checkpoint key or supervisor credential is needed.
func (r *Repository) RecordOfflineOwnerFence(ctx context.Context, expected authz.CheckpointTarget, pin [ed25519.PublicKeySize]byte, fence authz.OwnerFence, signature [ed25519.SignatureSize]byte) error {
	if ctx == nil || !r.Configured() || expected != fence.Target || !fence.VerifiedBy(pin, signature[:]) {
		return ErrCheckpointUnavailable
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockCheckpoint(ctx, tx, expected); err != nil {
		return err
	}
	// An exact retry is historical even after attachment, expiry or purge.
	// An observation that lost the original race can never fence a new owner.
	var same bool
	err = tx.QueryRow(ctx, `SELECT prior_attempt=$4 AND binding=$5 AND witness_key=$6 AND signature=$7
        FROM offline_owner_fences WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3`,
		expected.IsolationDomainID, expected.SessionID, expected.CheckpointID, fence.AttemptID, fence.Binding[:], pin[:], signature[:]).Scan(&same)
	if err == nil {
		if !same {
			return ErrCheckpointUnavailable
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	result, err := tx.Exec(ctx, `INSERT INTO offline_owner_fences
        (isolation_domain_id,session_id,checkpoint_id,prior_attempt,binding,witness_key,signature,contract)
        SELECT c.isolation_domain_id,c.session_id,c.checkpoint_id,c.correlation_id,$5,$6,$7,$8
        FROM offline_checkpoint_consumptions c
        JOIN offline_checkpoint_decisions d USING (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        LEFT JOIN offline_checkpoint_attachments a USING (isolation_domain_id,session_id,checkpoint_id)
        LEFT JOIN offline_owner_replacements r USING (isolation_domain_id,session_id,checkpoint_id)
        WHERE c.isolation_domain_id=$1 AND c.session_id=$2 AND c.checkpoint_id=$3 AND c.correlation_id=$4
          AND c.staged_startup AND d.action='restoreHistoryCheckpoint' AND d.outcome='allowed'
          AND a.checkpoint_id IS NULL AND r.checkpoint_id IS NULL`,
		expected.IsolationDomainID, expected.SessionID, expected.CheckpointID, fence.AttemptID, fence.Binding[:], pin[:], signature[:], authz.OwnerFenceContract)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrCheckpointUnavailable
	}
	return tx.Commit(ctx)
}

func lockCheckpoint(ctx context.Context, tx pgx.Tx, t authz.CheckpointTarget) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM offline_checkpoints WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3 FOR UPDATE`, t.IsolationDomainID, t.SessionID, t.CheckpointID)
	return err
}
