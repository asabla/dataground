package persistence

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
)

var (
	ErrSteeringConflict = errors.New("steering command conflicts with session history")
	ErrSteeringUnknown  = errors.New("steering delivery is unconfirmed")
	ErrSteeringMissing  = errors.New("steering receipt is unavailable")
)

type SteeringStatus string

const (
	SteeringUnknown      SteeringStatus = "unknown"
	SteeringWithheld     SteeringStatus = "withheld"
	SteeringAcknowledged SteeringStatus = "acknowledged"
)

type SteeringReceipt struct {
	Request        authz.SteeringRequest
	ActorID        string
	ActorKind      authn.PrincipalKind
	ServerSequence int64
	Status         SteeringStatus
}

// Only the transaction that appends a numbered entry receives a reservation.
// Receipt lookup never reconstructs delivery authority.
type SteeringReservation struct {
	entry    authz.SteeringDecision
	sequence int64
}

type SteeringDelivery struct {
	target   authz.SteeringTarget
	effectID string
}

func (r *Repository) BindSteeringTurn(ctx context.Context, target authz.SteeringTarget) error {
	if r == nil || r.pool == nil || !target.Valid() {
		return authz.ErrInvalid
	}
	result, err := r.pool.Exec(ctx, `
		INSERT INTO session_steering_targets(isolation_domain_id,session_id,service_id,revision_id,turn_id)
		SELECT isolation_domain_id,$2,service_id,id,$5 FROM service_revisions
		WHERE isolation_domain_id=$1 AND service_id=$3 AND id=$4 AND state='published'
		ON CONFLICT DO NOTHING`, target.IsolationDomainID, target.SessionID, target.ServiceID, target.RevisionID, target.TurnID)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrSteeringConflict
	}
	return nil
}

// AdmitSteering serializes competing controllers on the target row. Policy
// refusals, version conflicts and authorized reads all retain an audit record.
func (r *Repository) AdmitSteering(ctx context.Context, entry authz.SteeringDecision, digest [sha256.Size]byte, readOnly bool) (SteeringReceipt, *SteeringReservation, error) {
	if r == nil || r.pool == nil || entry.Phase() != authz.SteeringEntry {
		return SteeringReceipt{}, nil, authz.ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return SteeringReceipt{}, nil, err
	}
	defer tx.Rollback(ctx)
	request := entry.Request()
	target := request.Target
	var published bool
	err = tx.QueryRow(ctx, `
		SELECT revision.state='published'
		FROM session_steering_targets target
		JOIN service_revisions revision ON revision.isolation_domain_id=target.isolation_domain_id
			AND revision.id=target.revision_id AND revision.service_id=target.service_id
		WHERE target.isolation_domain_id=$1 AND target.session_id=$2 AND target.service_id=$3
			AND target.revision_id=$4 AND target.turn_id=$5 FOR UPDATE OF target`,
		target.IsolationDomainID, target.SessionID, target.ServiceID, target.RevisionID, target.TurnID).Scan(&published)
	if errors.Is(err, pgx.ErrNoRows) {
		return SteeringReceipt{}, nil, ErrSteeringMissing
	}
	if err != nil {
		return SteeringReceipt{}, nil, err
	}
	receipt, reservation, outcome := assessSteeringEntry(ctx, tx, entry, digest, readOnly, published)
	var sequence int64
	var digestValue []byte
	if reservation != nil {
		sequence, digestValue = reservation.sequence, digest[:]
	}
	if _, err := appendSteeringDecision(ctx, tx, entry, sequence, digestValue); err != nil {
		return SteeringReceipt{}, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SteeringReceipt{}, nil, err
	}
	return receipt, reservation, outcome
}

func assessSteeringEntry(ctx context.Context, tx pgx.Tx, entry authz.SteeringDecision, digest [sha256.Size]byte, readOnly, published bool) (SteeringReceipt, *SteeringReservation, error) {
	if err := steeringPermission(entry); err != nil {
		return SteeringReceipt{}, nil, err
	}
	receipt, err := readSteeringReceipt(ctx, tx, entry, digest)
	if !errors.Is(err, ErrSteeringMissing) || readOnly {
		return receipt, nil, err
	}
	if !published {
		return SteeringReceipt{}, nil, ErrSteeringConflict
	}
	request := entry.Request()
	if err := checkSteeringOrder(ctx, tx, request); err != nil {
		return SteeringReceipt{}, nil, err
	}
	next := request.ExpectedVersion + 1
	receipt = SteeringReceipt{
		Request: request, ActorID: entry.ActorID(), ActorKind: entry.ActorKind(),
		ServerSequence: next, Status: SteeringUnknown,
	}
	return receipt, &SteeringReservation{entry: entry, sequence: next}, nil
}

func steeringPermission(decision authz.SteeringDecision) error {
	switch decision.Outcome() {
	case authz.OutcomeAllowed:
		return nil
	case authz.OutcomeDenied:
		return authz.ErrDenied
	default:
		return authz.ErrUnavailable
	}
}

const steeringHistory = `
	FROM session_steering_decisions entry
	LEFT JOIN session_steering_decisions effect
		ON effect.isolation_domain_id=entry.isolation_domain_id AND effect.session_id=entry.session_id
		AND effect.server_sequence=entry.server_sequence AND effect.phase='effect'
	LEFT JOIN session_steering_acknowledgements ack
		ON ack.isolation_domain_id=effect.isolation_domain_id AND ack.session_id=effect.session_id AND ack.effect_id=effect.id
	WHERE entry.isolation_domain_id=$1 AND entry.session_id=$2 AND entry.phase='entry' AND entry.server_sequence IS NOT NULL`

func readSteeringReceipt(ctx context.Context, tx pgx.Tx, entry authz.SteeringDecision, digest [sha256.Size]byte) (SteeringReceipt, error) {
	request := entry.Request()
	receipt := SteeringReceipt{Request: request, ActorID: entry.ActorID(), ActorKind: entry.ActorKind()}
	var matches bool
	err := tx.QueryRow(ctx, `SELECT entry.connection_id,entry.correlation_id,entry.server_sequence,
		entry.actor_id=$4 AND entry.actor_kind=$5 AND entry.input_digest=$6 AND entry.client_sequence=$7 AND entry.expected_version=$8,
		CASE WHEN ack.effect_id IS NOT NULL THEN 'acknowledged'
		     WHEN effect.outcome IN ('denied','unavailable') THEN 'withheld' ELSE 'unknown' END`+
		steeringHistory+` AND entry.command_id=$3`,
		request.Target.IsolationDomainID, request.Target.SessionID, request.CommandID, entry.ActorID(), entry.ActorKind(),
		digest[:], request.ClientSequence, request.ExpectedVersion).Scan(&receipt.Request.ConnectionID, &receipt.Request.CorrelationID, &receipt.ServerSequence, &matches, &receipt.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return SteeringReceipt{}, ErrSteeringMissing
	}
	if err != nil {
		return SteeringReceipt{}, err
	}
	if !matches {
		return SteeringReceipt{}, ErrSteeringConflict
	}
	return receipt, nil
}

func checkSteeringOrder(ctx context.Context, tx pgx.Tx, request authz.SteeringRequest) error {
	// An unresolved effect fences subsequent commands, even after restart.
	var version, previous int64
	var pending bool
	err := tx.QueryRow(ctx, `SELECT entry.server_sequence,ack.effect_id IS NULL AND (effect.outcome IS NULL OR effect.outcome='allowed')`+
		steeringHistory+` ORDER BY entry.server_sequence DESC LIMIT 1`,
		request.Target.IsolationDomainID, request.Target.SessionID).Scan(&version, &pending)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if pending {
		return ErrSteeringUnknown
	}
	if version != request.ExpectedVersion {
		return ErrSteeringConflict
	}
	err = tx.QueryRow(ctx, `SELECT COALESCE(max(client_sequence),0) FROM session_steering_decisions
		WHERE isolation_domain_id=$1 AND session_id=$2 AND connection_id=$3 AND phase='entry' AND server_sequence IS NOT NULL`,
		request.Target.IsolationDomainID, request.Target.SessionID, request.ConnectionID).Scan(&previous)
	if err != nil {
		return err
	}
	if request.ClientSequence != previous+1 {
		return ErrSteeringConflict
	}
	return nil
}

func appendSteeringDecision(ctx context.Context, tx pgx.Tx, decision authz.SteeringDecision, sequence int64, digest []byte) (string, error) {
	request := decision.Request()
	policy := decision.Policy()
	id := identity.New("std")
	_, err := tx.Exec(ctx, `INSERT INTO session_steering_decisions(
		isolation_domain_id,session_id,id,command_id,connection_id,client_sequence,expected_version,actor_id,actor_kind,
		correlation_id,phase,policy_contract,policy_set_id,policy_digest,outcome,server_sequence,input_digest)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,nullif($13,''),nullif($14,''),$15,nullif($16::bigint,0),$17)`,
		request.Target.IsolationDomainID, request.Target.SessionID, id, request.CommandID, request.ConnectionID, request.ClientSequence,
		request.ExpectedVersion, decision.ActorID(), decision.ActorKind(), request.CorrelationID, decision.Phase(), authz.SteeringPolicyContract,
		policy.PolicySetID, policy.Digest, decision.Outcome(), sequence, digest)
	return id, err
}

// AuthorizeSteeringEffect resolves the current policy after the revision
// lock is acquired. Only the original reservation may claim this delivery.
func (r *Repository) AuthorizeSteeringEffect(ctx context.Context, reservation *SteeringReservation, decide func(context.Context) (authz.SteeringDecision, error)) (SteeringDelivery, error) {
	if r == nil || r.pool == nil || reservation == nil || reservation.sequence < 1 || decide == nil {
		return SteeringDelivery{}, authz.ErrInvalid
	}
	target := reservation.entry.Request().Target
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return SteeringDelivery{}, err
	}
	defer tx.Rollback(ctx)
	var published bool
	err = tx.QueryRow(ctx, `SELECT state='published' FROM service_revisions
		WHERE isolation_domain_id=$1 AND service_id=$2 AND id=$3 FOR SHARE`,
		target.IsolationDomainID, target.ServiceID, target.RevisionID).Scan(&published)
	if err != nil {
		return SteeringDelivery{}, err
	}
	if !published {
		return SteeringDelivery{}, ErrSteeringConflict
	}
	effect, err := decide(ctx)
	if err != nil {
		return SteeringDelivery{}, err
	}
	if effect.Phase() != authz.SteeringEffect || reservation.entry.Request() != effect.Request() ||
		reservation.entry.ActorID() != effect.ActorID() || reservation.entry.ActorKind() != effect.ActorKind() {
		return SteeringDelivery{}, authz.ErrInvalid
	}
	id, err := appendSteeringDecision(ctx, tx, effect, reservation.sequence, nil)
	if err != nil {
		return SteeringDelivery{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SteeringDelivery{}, err
	}
	if err := steeringPermission(effect); err != nil {
		return SteeringDelivery{}, err
	}
	return SteeringDelivery{target: target, effectID: id}, nil
}

func (r *Repository) AcknowledgeSteering(ctx context.Context, delivery SteeringDelivery) error {
	if r == nil || r.pool == nil || delivery.effectID == "" {
		return authz.ErrInvalid
	}
	result, err := r.pool.Exec(ctx, `INSERT INTO session_steering_acknowledgements(isolation_domain_id,session_id,effect_id)
		SELECT isolation_domain_id,session_id,id FROM session_steering_decisions
		WHERE isolation_domain_id=$1 AND session_id=$2 AND id=$3 AND phase='effect' AND outcome='allowed'`,
		delivery.target.IsolationDomainID, delivery.target.SessionID, delivery.effectID)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrSteeringConflict
	}
	return nil
}
