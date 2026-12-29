package persistence

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
)

// Every reservation, delivery decision and handoff takes the same root lock.
// Read the latest turn in a second statement so a waiter sees the preceding
// owner's committed transition under PostgreSQL READ COMMITTED isolation.
func lockSteeringTurn(ctx context.Context, tx pgx.Tx, target authz.SteeringTarget, history bool) (int64, error) {
	var published bool
	err := tx.QueryRow(ctx, `
		SELECT revision.state='published'
		FROM session_steering_targets root
		JOIN service_revisions revision ON revision.isolation_domain_id=root.isolation_domain_id
			AND revision.id=root.revision_id AND revision.service_id=root.service_id
		WHERE root.isolation_domain_id=$1 AND root.session_id=$2 AND root.service_id=$3 AND root.revision_id=$4
		FOR UPDATE OF root FOR SHARE OF revision`,
		target.IsolationDomainID, target.SessionID, target.ServiceID, target.RevisionID).Scan(&published)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrSteeringMissing
	}
	if err != nil {
		return 0, err
	}
	var ordinal int64
	var retired bool
	err = tx.QueryRow(ctx, `
		SELECT t.ordinal,r.turn_id IS NOT NULL FROM session_steering_turns t
		LEFT JOIN session_steering_retirements r USING (isolation_domain_id,session_id,turn_id)
		WHERE t.isolation_domain_id=$1 AND t.session_id=$2 AND t.turn_id=$3`,
		target.IsolationDomainID, target.SessionID, target.TurnID).Scan(&ordinal, &retired)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrSteeringMissing
	}
	if err != nil {
		return 0, err
	}
	if !history && (!published || retired) {
		return 0, ErrSteeringConflict
	}
	return ordinal, nil
}

type SteeringRetirement struct {
	target  authz.SteeringTarget
	ordinal int64
}

// RetireSteeringTurn can withhold an entry that never acquired effect
// permission. The root lock excludes a late claim on the same reservation.
func (r *Repository) RetireSteeringTurn(ctx context.Context, target authz.SteeringTarget, version int64, outcome string) (*SteeringRetirement, error) {
	if r == nil || r.pool == nil || !target.Valid() || version < 0 {
		return nil, authz.ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	ordinal, err := lockSteeringTurn(ctx, tx, target, false)
	if err != nil {
		return nil, err
	}
	last, err := latestSteeringCommand(ctx, tx, target)
	if err != nil {
		return nil, err
	}
	if last.sequence != version {
		return nil, ErrSteeringConflict
	}
	var withheld *string
	if last.status == SteeringUnknown {
		if last.claimed {
			return nil, ErrSteeringUnknown
		}
		withheld = &last.id
	}
	_, err = tx.Exec(ctx, `INSERT INTO session_steering_retirements
		(isolation_domain_id,session_id,turn_id,server_version,terminal_outcome,withheld_entry_id)
		VALUES ($1,$2,$3,$4,$5,$6)`, target.IsolationDomainID, target.SessionID, target.TurnID, version, outcome, withheld)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &SteeringRetirement{target: target, ordinal: ordinal}, nil
}

// ContinueSteeringTurn derives the session scope from the retirement. Unique
// ordinal and turn constraints exclude competing successors and reused IDs.
func (r *Repository) ContinueSteeringTurn(ctx context.Context, retirement *SteeringRetirement, turnID string) (authz.SteeringTarget, error) {
	if r == nil || r.pool == nil || retirement == nil || retirement.ordinal < 1 {
		return authz.SteeringTarget{}, authz.ErrInvalid
	}
	next := retirement.target
	next.TurnID = turnID
	if !next.Valid() {
		return authz.SteeringTarget{}, authz.ErrInvalid
	}
	result, err := r.pool.Exec(ctx, `INSERT INTO session_steering_turns (isolation_domain_id,session_id,turn_id,ordinal)
		SELECT t.isolation_domain_id,t.session_id,$5,t.ordinal+1
		FROM session_steering_turns t JOIN session_steering_retirements r USING (isolation_domain_id,session_id,turn_id)
		JOIN session_steering_targets root USING (isolation_domain_id,session_id)
		JOIN service_revisions rev ON rev.isolation_domain_id=root.isolation_domain_id
			AND rev.id=root.revision_id AND rev.service_id=root.service_id
		WHERE t.isolation_domain_id=$1 AND t.session_id=$2 AND t.turn_id=$3 AND t.ordinal=$4
			AND root.service_id=$6 AND root.revision_id=$7 AND rev.state='published' FOR SHARE OF rev
		ON CONFLICT DO NOTHING`, next.IsolationDomainID, next.SessionID, retirement.target.TurnID, retirement.ordinal, turnID, next.ServiceID, next.RevisionID)
	if err != nil {
		return authz.SteeringTarget{}, err
	}
	if result.RowsAffected() != 1 {
		return authz.SteeringTarget{}, ErrSteeringConflict
	}
	return next, nil
}
