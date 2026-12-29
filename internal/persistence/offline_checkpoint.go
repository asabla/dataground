package persistence

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/workspace"
)

// Collapse missing, altered and already consumed objects into one safe error.
var ErrCheckpointUnavailable = errors.New("offline checkpoint unavailable")

type CurrentCheckpointPolicy func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy

// The operator supplies a separate high-entropy key outside PostgreSQL.
// The envelope uses AES-256-GCM with a fresh library-generated nonce.
type OfflineCheckpointStore struct {
	ownerPolicy  CurrentCheckpointPolicy
	ownerStopped OwnerStopped
	history      bool
	repo         *Repository
	auth         *authn.AuditedAuthenticator
	policy       CurrentCheckpointPolicy
	aead         cipher.AEAD
}

func NewOfflineCheckpointStore(repo *Repository, authenticator authn.Authenticator, policy CurrentCheckpointPolicy, key [32]byte) (*OfflineCheckpointStore, error) {
	if repo == nil || repo.pool == nil || policy == nil || key == ([32]byte{}) {
		return nil, authz.ErrInvalid
	}
	if _, wrapped := authenticator.(*authn.AuditedAuthenticator); wrapped {
		return nil, authn.ErrUnavailable
	}
	audited, err := authn.NewAuditedAuthenticator(authenticator, repo)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &OfflineCheckpointStore{repo: repo, auth: audited, policy: policy, aead: aead}, nil
}

// WithNativeHistory opts a separate store into the v3 authority and envelope.
// Neither a v1 nor a v2 wildcard permit can authorize this mode.
func (s OfflineCheckpointStore) WithNativeHistory() *OfflineCheckpointStore {
	s.history = true
	return &s
}

func (s *OfflineCheckpointStore) NativeHistoryEnabled() bool {
	return s != nil && s.history
}

func (s *OfflineCheckpointStore) restoreAction() authz.CheckpointAction {
	if s.NativeHistoryEnabled() {
		return authz.RestoreHistoryCheckpoint
	}
	return authz.RestoreWorkspaceCheckpoint
}

type checkpointAttempt struct {
	target      authz.CheckpointTarget
	action      authz.CheckpointAction
	actor       authn.Principal
	correlation string
}

func (s *OfflineCheckpointStore) enter(ctx context.Context, target authz.CheckpointTarget, credential []byte, action authz.CheckpointAction) (checkpointAttempt, error) {
	if s == nil || s.auth == nil || ctx == nil || !target.Valid() {
		return checkpointAttempt{}, authz.ErrInvalid
	}
	attempt := checkpointAttempt{target: target, action: action, correlation: identity.New("cor")}
	scoped, err := authn.WithAuthenticationAttemptScope(ctx, authn.AuthenticationAttemptScope{IsolationDomainID: target.IsolationDomainID, CorrelationID: attempt.correlation})
	if err != nil {
		return checkpointAttempt{}, err
	}
	attempt.actor, err = s.auth.Authenticate(scoped, credential)
	if err != nil {
		return checkpointAttempt{}, err
	}
	if !attempt.actor.AllowsIsolationDomain(target.IsolationDomainID) {
		return checkpointAttempt{}, authz.ErrDenied
	}
	return attempt, s.authorize(ctx, attempt, authz.CheckpointEntry, nil)
}

// Denials also commit their audit row. An allowed effect and its unique
// storage receipt share one transaction, including on concurrent restore.
func (s *OfflineCheckpointStore) authorize(ctx context.Context, a checkpointAttempt, phase authz.CheckpointPhase, apply func(pgx.Tx) error) error {
	tx, err := s.repo.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	t := a.target
	// Serialize attachment and replacement before taking a fresh snapshot
	// of the current attempt and re-evaluating the effect policy.
	if phase == authz.CheckpointEffect && (a.action == authz.RestoreHistoryCheckpoint || a.action == authz.ReplaceOfflineOwner) {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM offline_checkpoints WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3 FOR UPDATE`, t.IsolationDomainID, t.SessionID, t.CheckpointID); err != nil {
			return err
		}
	}
	resolve := s.policy
	if a.action == authz.ReplaceOfflineOwner {
		resolve = s.ownerPolicy
	}
	policy := resolve(ctx, t)
	outcome, descriptor := policy.Decide(ctx, a.actor, t, a.action, phase)
	_, err = tx.Exec(ctx, `INSERT INTO offline_checkpoint_decisions
		(isolation_domain_id,session_id,checkpoint_id,correlation_id,phase,action,actor_id,actor_kind,policy_contract,policy_set_id,policy_digest,outcome)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,nullif($10,''),nullif($11,''),$12)`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, a.correlation, phase, a.action, a.actor.ID(), a.actor.Kind(), a.action.Contract(), descriptor.PolicySetID, descriptor.Digest, outcome)
	if err != nil {
		return err
	}
	var result error
	switch outcome {
	case authz.OutcomeAllowed:
		if apply != nil {
			result = apply(tx)
			if result != nil && !errors.Is(result, ErrCheckpointUnavailable) {
				return result
			}
		}
	case authz.OutcomeDenied:
		result = authz.ErrDenied
	default:
		result = authz.ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return result
}

func (a checkpointAttempt) associatedData(binding [32]byte) ([]byte, error) {
	if binding == ([32]byte{}) {
		return nil, authz.ErrInvalid
	}
	return json.Marshal(struct {
		Version string
		Target  authz.CheckpointTarget
		Binding [32]byte
	}{a.action.Contract(), a.target, binding})
}

// Save takes ownership of the private buffer returned by prepare. A lost
// commit reply can be retried with the identical binding and continuation.
func (s *OfflineCheckpointStore) Save(ctx context.Context, target authz.CheckpointTarget, credential []byte, prepare func(context.Context) ([32]byte, []byte, error)) error {
	return s.save(ctx, target, credential, authz.SaveCheckpoint, prepare)
}

// The v2 envelope contains a length-prefixed continuation and the normalized
// archive. One authenticated write makes their lifetimes indivisible.
func (s *OfflineCheckpointStore) SaveWorkspaceCheckpoint(ctx context.Context, target authz.CheckpointTarget, credential []byte, prepare func(context.Context) ([32]byte, []byte, error)) error {
	action := authz.SaveWorkspaceCheckpoint
	if s.NativeHistoryEnabled() {
		action = authz.SaveHistoryCheckpoint
	}
	return s.save(ctx, target, credential, action, prepare)
}

func (s *OfflineCheckpointStore) save(ctx context.Context, target authz.CheckpointTarget, credential []byte, action authz.CheckpointAction, prepare func(context.Context) ([32]byte, []byte, error)) error {
	if prepare == nil {
		return authz.ErrInvalid
	}
	attempt, err := s.enter(ctx, target, credential, action)
	if err != nil {
		return err
	}
	binding, plain, err := prepare(ctx)
	defer clear(plain)
	if err != nil {
		return err
	}
	limit := 4096
	if action == authz.SaveWorkspaceCheckpoint || action == authz.SaveHistoryCheckpoint {
		limit = workspace.MaximumCheckpointBytes
	}
	if len(plain) == 0 || len(plain) > limit {
		return authz.ErrInvalid
	}
	aad, err := attempt.associatedData(binding)
	if err != nil {
		return err
	}
	sealed := s.aead.Seal(nil, nil, plain, aad)
	return s.authorize(ctx, attempt, authz.CheckpointEffect, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, `INSERT INTO offline_checkpoints
		(isolation_domain_id,session_id,checkpoint_id,correlation_id,envelope,contract)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			target.IsolationDomainID, target.SessionID, target.CheckpointID, attempt.correlation, sealed, action.Contract())
		if err != nil || result.RowsAffected() == 1 {
			return err
		}
		previous, err := s.open(ctx, tx, attempt, aad)
		if err != nil {
			return err
		}
		defer clear(previous)
		if !bytes.Equal(previous, plain) {
			return ErrCheckpointUnavailable
		}
		return nil
	})
}

func (s *OfflineCheckpointStore) open(ctx context.Context, tx pgx.Tx, attempt checkpointAttempt, aad []byte) ([]byte, error) {
	target := attempt.target
	var envelope []byte
	err := tx.QueryRow(ctx, `SELECT envelope FROM offline_checkpoints
		WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3 AND contract=$4`,
		target.IsolationDomainID, target.SessionID, target.CheckpointID, attempt.action.Contract()).Scan(&envelope)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCheckpointUnavailable
	}
	if err != nil {
		return nil, err
	}
	plain, err := s.aead.Open(nil, nil, envelope, aad)
	if err != nil {
		return nil, ErrCheckpointUnavailable
	}
	return plain, nil
}

// Consume releases the private buffer only to the transaction that committed
// consumption. A missing commit reply must never release a second copy.
func (s *OfflineCheckpointStore) Consume(ctx context.Context, target authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error)) ([]byte, error) {
	plain, _, err := s.consume(ctx, target, credential, authz.RestoreCheckpoint, verify, false)
	return plain, err
}

func (s *OfflineCheckpointStore) ConsumeWorkspaceCheckpoint(ctx context.Context, target authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error)) ([]byte, error) {
	plain, _, err := s.consume(ctx, target, credential, s.restoreAction(), verify, false)
	return plain, err
}

func (s *OfflineCheckpointStore) consume(ctx context.Context, target authz.CheckpointTarget, credential []byte, action authz.CheckpointAction, verify func(context.Context) ([32]byte, error), staged bool) ([]byte, string, error) {
	if verify == nil {
		return nil, "", authz.ErrInvalid
	}
	attempt, err := s.enter(ctx, target, credential, action)
	if err != nil {
		return nil, "", err
	}
	binding, err := verify(ctx)
	if err != nil {
		return nil, "", err
	}
	aad, err := attempt.associatedData(binding)
	if err != nil {
		return nil, "", err
	}
	var plain []byte
	err = s.authorize(ctx, attempt, authz.CheckpointEffect, func(tx pgx.Tx) error {
		var err error
		plain, err = s.open(ctx, tx, attempt, aad)
		if err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `INSERT INTO offline_checkpoint_consumptions
		(isolation_domain_id,session_id,checkpoint_id,correlation_id,staged_startup)
		VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`,
			target.IsolationDomainID, target.SessionID, target.CheckpointID, attempt.correlation, staged)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return ErrCheckpointUnavailable
		}
		return nil
	})
	if err != nil {
		clear(plain)
		return nil, "", err
	}
	return plain, attempt.correlation, nil
}
