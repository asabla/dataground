package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
)

// The outcome FK takes a key-share lock on this reservation. Check for an
// outcome in a fresh snapshot after any wait for its insertion to commit.
func lockActiveFollowup(ctx context.Context, tx pgx.Tx, t authz.FollowupTarget, id string) error {
	var active bool
	err := tx.QueryRow(ctx, `SELECT true FROM offline_followup_reservations
        WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3 AND correlation_id=$4 AND turn_id=$5
        FOR UPDATE`, t.IsolationDomainID, t.SessionID, t.CheckpointID, id, t.TurnID).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCheckpointUnavailable
	}
	if err != nil {
		return err
	}
	err = tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM offline_followup_outcomes
        WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3)
        AND NOT EXISTS(SELECT 1 FROM offline_followup_fences
        WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3)`, t.IsolationDomainID, t.SessionID, t.CheckpointID).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return ErrCheckpointUnavailable
	}
	return nil
}

// The invocation, original runtime attempt, checkpoint, policies and grant
// are already locked. Never revive a lease that expired while waiting, or
// shorten an existing lease when the synthetic grant has less time left.
func (w *checkpointWorker) extendFollowup(ctx context.Context, tx pgx.Tx, a checkpointAttempt, grantExpiry time.Time) error {
	c, t := w.claim, a.target
	result, err := tx.Exec(ctx, `
        WITH renewed AS (
            UPDATE invocation_execution_operations op
            SET lease_expires_at=greatest(op.lease_expires_at,
                    least(clock_timestamp()+interval '30 seconds',op.deadline_at,cp.expires_at,$7::timestamptz)),
                updated_at=clock_timestamp()
            FROM offline_checkpoints cp
            WHERE op.isolation_domain_id=$1 AND op.id=$2 AND op.lease_owner=$3 AND op.lease_token=$4
              AND op.lease_expires_at>clock_timestamp() AND op.deadline_at>clock_timestamp()
              AND cp.isolation_domain_id=$1 AND cp.session_id=$5 AND cp.checkpoint_id=$6
            RETURNING op.lease_expires_at
        )
        INSERT INTO offline_followup_renewals
            (isolation_domain_id,session_id,checkpoint_id,correlation_id,reservation_id,lease_expires_at)
        SELECT $1,$5,$6,$8,$9,lease_expires_at FROM renewed`,
		t.IsolationDomainID, c.ID, c.LeaseOwner, c.FencingToken, t.SessionID, t.CheckpointID, grantExpiry, a.correlation, a.renewalOf)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}
