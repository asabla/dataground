package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
)

var ErrSteeringLeaseLost = errors.New("steering owner lease is unavailable")

const SteeringLeaseDuration = 30 * time.Second

// A fresh claim ID identifies one incarnation of the worker. Receipt reads
// use the zero value and can never acquire delivery authority.
type SteeringOwner struct{ id string }

func NewSteeringOwner() SteeringOwner {
	return SteeringOwner{id: identity.New("own")}
}

func insertSteeringOwner(ctx context.Context, tx pgx.Tx, target authz.SteeringTarget, owner SteeringOwner, generation int64) error {
	result, err := tx.Exec(ctx, `INSERT INTO session_steering_owners
		(isolation_domain_id,session_id,turn_id,generation,owner_id,expires_at)
		VALUES ($1,$2,$3,$4,$5,clock_timestamp()+$6::interval) ON CONFLICT DO NOTHING`,
		target.IsolationDomainID, target.SessionID, target.TurnID, generation, owner.id, SteeringLeaseDuration)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrSteeringConflict
	}
	return nil
}

// The root row serializes all ownership transitions. Check the database
// clock after waiting for it, including after any policy lookup.
func checkSteeringOwner(ctx context.Context, tx pgx.Tx, target authz.SteeringTarget, owner SteeringOwner) error {
	var active bool
	err := tx.QueryRow(ctx, `SELECT owner_id=$4 AND expires_at>clock_timestamp() AND e.observed_at IS NULL
		FROM session_steering_owners LEFT JOIN session_steering_expirations e USING (isolation_domain_id,session_id,turn_id,generation)
		WHERE isolation_domain_id=$1 AND session_id=$2 AND turn_id=$3
		ORDER BY generation DESC LIMIT 1`, target.IsolationDomainID, target.SessionID, target.TurnID, owner.id).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
		return ErrSteeringLeaseLost
	}
	return err
}

func (r *Repository) CheckSteeringOwner(ctx context.Context, target authz.SteeringTarget, owner SteeringOwner) error {
	_, err := r.steeringLease(ctx, target, owner, false)
	return err
}

func (r *Repository) RenewSteeringOwner(ctx context.Context, target authz.SteeringTarget, owner SteeringOwner) (time.Time, error) {
	return r.steeringLease(ctx, target, owner, true)
}

func (r *Repository) steeringLease(ctx context.Context, target authz.SteeringTarget, owner SteeringOwner, renew bool) (time.Time, error) {
	if ctx == nil || r == nil || r.pool == nil || !target.Valid() || owner.id == "" {
		return time.Time{}, authz.ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return time.Time{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := lockSteeringTurn(ctx, tx, target, steeringActive); err != nil {
		return time.Time{}, err
	}
	if err := checkSteeringOwner(ctx, tx, target, owner); err != nil {
		return time.Time{}, err
	}
	if !renew {
		return time.Time{}, nil
	}
	var expires time.Time
	err = tx.QueryRow(ctx, `UPDATE session_steering_owners SET expires_at=clock_timestamp()+$5::interval
		WHERE isolation_domain_id=$1 AND session_id=$2 AND turn_id=$3 AND owner_id=$4 AND expires_at>clock_timestamp()
		RETURNING expires_at`, target.IsolationDomainID, target.SessionID, target.TurnID, owner.id, SteeringLeaseDuration).Scan(&expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, ErrSteeringLeaseLost
	}
	if err != nil {
		return time.Time{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return time.Time{}, err
	}
	return expires, nil
}
