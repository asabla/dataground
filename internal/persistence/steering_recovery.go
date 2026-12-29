package persistence

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
)

// ExpiredSteeringTurns pages by session within one domain. Repeat from the
// beginning on the next sweep to pick up expirations behind the cursor.
func (r *Repository) ExpiredSteeringTurns(ctx context.Context, domain, afterSession string, limit int) ([]authz.SteeringTarget, error) {
	if ctx == nil || r == nil || r.pool == nil || domain == "" || limit < 1 || limit > 100 {
		return nil, authz.ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `
		SELECT root.service_id,root.revision_id,root.session_id,t.turn_id
		FROM session_steering_targets root
		JOIN LATERAL (
		 SELECT turn_id FROM session_steering_turns
		 WHERE isolation_domain_id=root.isolation_domain_id AND session_id=root.session_id
		 ORDER BY ordinal DESC LIMIT 1
		) t ON true
		JOIN LATERAL (
		 SELECT expires_at,e.observed_at FROM session_steering_owners
		 LEFT JOIN session_steering_expirations e USING (isolation_domain_id,session_id,turn_id,generation)
		 WHERE isolation_domain_id=root.isolation_domain_id AND session_id=root.session_id AND turn_id=t.turn_id
		 ORDER BY generation DESC LIMIT 1
		) o ON true
		WHERE root.isolation_domain_id=$1 AND root.session_id>$2 AND (o.expires_at<=statement_timestamp() OR o.observed_at IS NOT NULL)
		ORDER BY root.session_id LIMIT $3`, domain, afterSession, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var targets []authz.SteeringTarget
	for rows.Next() {
		target := authz.SteeringTarget{IsolationDomainID: domain}
		if err := rows.Scan(&target.ServiceID, &target.RevisionID, &target.SessionID, &target.TurnID); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, rows.Err()
}

// SteeringRecovery describes the journal when expiry was observed. A late
// acknowledgement may subsequently settle an unknown receipt.
type SteeringRecovery struct {
	Target        authz.SteeringTarget
	Generation    int64
	ServerVersion int64
	LastStatus    SteeringStatus
	Retired       bool
}

type steeringLeaseHead struct {
	generation       int64
	owner            string
	expired, retired bool
}

func latestSteeringLease(ctx context.Context, tx pgx.Tx, target authz.SteeringTarget) (steeringLeaseHead, error) {
	var head steeringLeaseHead
	err := tx.QueryRow(ctx, `
		SELECT o.generation,o.owner_id,o.expires_at<=clock_timestamp() OR e.observed_at IS NOT NULL,r.turn_id IS NOT NULL
		FROM session_steering_owners o
		LEFT JOIN session_steering_expirations e USING (isolation_domain_id,session_id,turn_id,generation)
		LEFT JOIN session_steering_retirements r USING (isolation_domain_id,session_id,turn_id)
		WHERE o.isolation_domain_id=$1 AND o.session_id=$2 AND o.turn_id=$3
		 AND o.turn_id=(SELECT turn_id FROM session_steering_turns
		  WHERE isolation_domain_id=$1 AND session_id=$2 ORDER BY ordinal DESC LIMIT 1)
		ORDER BY o.generation DESC LIMIT 1`, target.IsolationDomainID, target.SessionID, target.TurnID).Scan(&head.generation, &head.owner, &head.expired, &head.retired)
	if errors.Is(err, pgx.ErrNoRows) {
		return steeringLeaseHead{}, ErrSteeringLeaseLost
	}
	return head, err
}

// ReconcileSteeringOwner needs no runtime handle. Expiry fences an
// unclaimed reservation, but cannot tell us whether an allowed effect ran.
func (r *Repository) ReconcileSteeringOwner(ctx context.Context, target authz.SteeringTarget) (SteeringRecovery, error) {
	if ctx == nil || r == nil || r.pool == nil || !target.Valid() {
		return SteeringRecovery{}, authz.ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return SteeringRecovery{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := lockSteeringTurn(ctx, tx, target, steeringHistoryRead); err != nil {
		return SteeringRecovery{}, err
	}
	head, err := latestSteeringLease(ctx, tx, target)
	if err != nil {
		return SteeringRecovery{}, err
	}
	if !head.expired {
		return SteeringRecovery{}, ErrSteeringConflict
	}
	result := SteeringRecovery{Target: target, Generation: head.generation, Retired: head.retired}
	err = tx.QueryRow(ctx, `SELECT server_version,coalesce(last_status,'') FROM session_steering_expirations
		WHERE isolation_domain_id=$1 AND session_id=$2 AND turn_id=$3 AND generation=$4`,
		target.IsolationDomainID, target.SessionID, target.TurnID, head.generation).Scan(&result.ServerVersion, &result.LastStatus)
	if err == nil {
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return SteeringRecovery{}, err
	}

	last, err := latestSteeringCommand(ctx, tx, target)
	if err != nil {
		return SteeringRecovery{}, err
	}
	var withheld *string
	if last.status == SteeringUnknown && !last.claimed {
		withheld = &last.id
		last.status = SteeringWithheld
	}
	_, err = tx.Exec(ctx, `INSERT INTO session_steering_expirations
		(isolation_domain_id,session_id,turn_id,generation,server_version,last_status,withheld_entry_id)
		VALUES ($1,$2,$3,$4,$5,nullif($6,''),$7)`, target.IsolationDomainID, target.SessionID, target.TurnID, head.generation, last.sequence, last.status, withheld)
	if err != nil {
		return SteeringRecovery{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SteeringRecovery{}, err
	}
	result.ServerVersion, result.LastStatus = last.sequence, last.status
	return result, nil
}

// ReclaimSteeringTurn grants a new generation only after reconciliation.
// The journal determines whether this handle can steer or only hand off.
func (r *Repository) ReclaimSteeringTurn(ctx context.Context, recovery SteeringRecovery, owner SteeringOwner, binding [32]byte) (*SteeringRetirement, error) {
	target := recovery.Target
	if ctx == nil || r == nil || r.pool == nil || !target.Valid() || recovery.Generation < 1 || owner.id == "" || binding == ([32]byte{}) {
		return nil, authz.ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	access := steeringActive
	if recovery.Retired {
		access = steeringRetired
	}
	ordinal, err := lockSteeringTurn(ctx, tx, target, access)
	if err != nil {
		return nil, err
	}
	head, err := latestSteeringLease(ctx, tx, target)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(binding[:])
	var verified bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM session_steering_turns t JOIN session_steering_expirations e USING (isolation_domain_id,session_id,turn_id)
		WHERE t.isolation_domain_id=$1 AND t.session_id=$2 AND t.turn_id=$3 AND t.binding_digest=$4 AND e.generation=$5
	)`, target.IsolationDomainID, target.SessionID, target.TurnID, digest[:], recovery.Generation).Scan(&verified)
	if err != nil {
		return nil, err
	}
	if !verified {
		return nil, ErrSteeringConflict
	}

	// A retry after a lost reply only returns the original, still live grant.
	replay := head.generation == recovery.Generation+1 && head.owner == owner.id && !head.expired
	if !replay {
		if head.generation != recovery.Generation || !head.expired {
			return nil, ErrSteeringConflict
		}
		if err := insertSteeringOwner(ctx, tx, target, owner, head.generation+1); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if head.retired {
		return &SteeringRetirement{target: target, ordinal: ordinal, owner: owner}, nil
	}
	return nil, nil
}
