package persistence

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
)

type steeringTurnAccess int

const (
	steeringActive steeringTurnAccess = iota
	steeringRetired
	steeringHistoryRead
)

// Every reservation, delivery decision and handoff takes the same root lock.
// Read the latest turn in a second statement so a waiter sees the preceding
// owner's committed transition under PostgreSQL READ COMMITTED isolation.
func lockSteeringTurn(ctx context.Context, tx pgx.Tx, target authz.SteeringTarget, access steeringTurnAccess) (int64, error) {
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
	if access != steeringHistoryRead && (!published || retired != (access == steeringRetired)) {
		return 0, ErrSteeringConflict
	}
	return ordinal, nil
}

type SteeringRetirement struct {
	target  authz.SteeringTarget
	ordinal int64
	owner   SteeringOwner
}

// RetireSteeringTurn can withhold an entry that never acquired effect
// permission. The root lock excludes a late claim on the same reservation.
func (r *Repository) RetireSteeringTurn(ctx context.Context, target authz.SteeringTarget, version int64, outcome string, owner SteeringOwner) (*SteeringRetirement, error) {
	if r == nil || r.pool == nil || !target.Valid() || version < 0 {
		return nil, authz.ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	ordinal, err := lockSteeringTurn(ctx, tx, target, steeringActive)
	if err != nil {
		return nil, err
	}
	if err := checkSteeringOwner(ctx, tx, target, owner); err != nil {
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
		(isolation_domain_id,session_id,turn_id,server_version,terminal_outcome,withheld_entry_id,owner_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, target.IsolationDomainID, target.SessionID, target.TurnID, version, outcome, withheld, owner.id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &SteeringRetirement{target: target, ordinal: ordinal, owner: owner}, nil
}

// ContinueSteeringTurn derives the session scope from the retirement. Unique
// ordinal and turn constraints exclude competing successors and reused IDs.
func (r *Repository) ContinueSteeringTurn(ctx context.Context, retirement *SteeringRetirement, turnID string, owner SteeringOwner, binding [32]byte) (authz.SteeringTarget, error) {
	if r == nil || r.pool == nil || retirement == nil || retirement.ordinal < 1 {
		return authz.SteeringTarget{}, authz.ErrInvalid
	}
	next := retirement.target
	next.TurnID = turnID
	if !next.Valid() {
		return authz.SteeringTarget{}, authz.ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return authz.SteeringTarget{}, err
	}
	defer tx.Rollback(ctx)
	// The retirement proves completion. Recheck publication and the lease
	// under the root lock before assigning the next handle.
	if _, err := lockSteeringTurn(ctx, tx, retirement.target, steeringRetired); err != nil {
		return authz.SteeringTarget{}, err
	}
	if err := checkSteeringOwner(ctx, tx, retirement.target, retirement.owner); err != nil {
		return authz.SteeringTarget{}, err
	}
	if err := insertSteeringTurn(ctx, tx, next, retirement.ordinal+1, owner, binding); err != nil {
		return authz.SteeringTarget{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return authz.SteeringTarget{}, err
	}
	return next, nil
}
