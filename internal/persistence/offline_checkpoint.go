package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"time"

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
	followup          CurrentFollowupPolicy
	reconcileFollowup CurrentFollowupPolicy
	worker            *checkpointWorker
	route             authz.HostRoute
	localHost         string
	hostPolicy        CurrentCheckpointPolicy
	ownerPolicy       CurrentCheckpointPolicy
	witnessKey        [32]byte
	history           bool
	repo              *Repository
	auth              *authn.AuditedAuthenticator
	policy            CurrentCheckpointPolicy
	keys              checkpointKeys
}

func NewOfflineCheckpointStore(repo *Repository, authenticator authn.Authenticator, policy CurrentCheckpointPolicy, key [32]byte) (*OfflineCheckpointStore, error) {
	return NewRotatingCheckpointStore(repo, authenticator, policy, CheckpointKeyring{
		Active: 1, Keys: map[int64][32]byte{1: key}, Retention: 24 * time.Hour,
	})
}

func NewRotatingCheckpointStore(repo *Repository, authenticator authn.Authenticator, policy CurrentCheckpointPolicy, ring CheckpointKeyring) (*OfflineCheckpointStore, error) {
	if repo == nil || repo.pool == nil || policy == nil {
		return nil, authz.ErrInvalid
	}
	if _, wrapped := authenticator.(*authn.AuditedAuthenticator); wrapped {
		return nil, authn.ErrUnavailable
	}
	audited, err := authn.NewAuditedAuthenticator(authenticator, repo)
	if err != nil {
		return nil, err
	}
	keys, err := ring.freeze()
	if err != nil {
		return nil, err
	}
	return &OfflineCheckpointStore{repo: repo, auth: audited, policy: policy, keys: keys}, nil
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

// WithHostRecovery selects a separate v4 envelope. The caller must pin
// placement and the local host incarnation independently of the checkpoint.
func (s OfflineCheckpointStore) WithHostRecovery(route authz.HostRoute, localHost string, policy CurrentCheckpointPolicy) (*OfflineCheckpointStore, error) {
	if !route.Valid() || (localHost != route.Source && localHost != route.Destination) || policy == nil {
		return nil, authz.ErrInvalid
	}
	s.route, s.localHost, s.hostPolicy = route, localHost, policy
	s.history = true
	return &s, nil
}

// CheckpointHostID pins the launcher to the same placement as the store.
// An empty ID selects the original single-host transport.
func (s *OfflineCheckpointStore) CheckpointHostID() string {
	if s == nil {
		return ""
	}
	return s.localHost
}

func (s *OfflineCheckpointStore) hosted() bool { return s != nil && s.localHost != "" }
func (s *OfflineCheckpointStore) destination() bool {
	return s.hosted() && s.localHost == s.route.Destination
}

func (s *OfflineCheckpointStore) restoreAction() authz.CheckpointAction {
	if s.hosted() {
		return authz.RestoreHostedCheckpoint
	}
	if s.NativeHistoryEnabled() {
		return authz.RestoreHistoryCheckpoint
	}
	return authz.RestoreWorkspaceCheckpoint
}

type checkpointAttempt struct {
	renewalOf   string
	invocation  *checkpointInvocation
	route       authz.HostRoute
	localHost   string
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
	if action.Contract() == authz.HostedCheckpointContract || action.Contract() == authz.HostRecoveryContract {
		attempt.route, attempt.localHost = s.route, s.localHost
		if s.worker != nil {
			attempt.invocation = &checkpointInvocation{OperationID: s.worker.claim.ID, EffectID: s.worker.effect.EffectID}
		}
	}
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
	_, err := s.authorizeBounded(ctx, a, phase, apply)
	return err
}

func (s *OfflineCheckpointStore) authorizeBounded(ctx context.Context, a checkpointAttempt, phase authz.CheckpointPhase, apply func(pgx.Tx) error) (time.Time, error) {
	var deadline time.Time
	var worker workerDecision
	var err error
	if s.worker != nil {
		worker, err = s.worker.check(ctx, s.repo, a)
		if err != nil {
			return time.Time{}, err
		}
	}
	tx, err := s.repo.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return time.Time{}, err
	}
	defer tx.Rollback(ctx)
	t := a.target
	// Recheck policy after waiting for any concurrent change of generation,
	// owner, attachment or expiry. Saves serialize first use within a domain.
	if phase == authz.CheckpointEffect {
		if isCheckpointSave(a.action) {
			_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('offline-checkpoint:' || $1,0))`, t.IsolationDomainID)
		} else {
			err = lockCheckpoint(ctx, tx, t)
		}
		if err != nil {
			return time.Time{}, err
		}
	}
	var grantExpiry time.Time
	if s.worker != nil {
		grantExpiry, err = worker.lock(ctx, tx)
		if errors.Is(err, ErrProviderCredentialUnauthorized) {
			// No checkpoint effect has run. Preserve the denied grant decision.
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return time.Time{}, commitErr
			}
			return time.Time{}, err
		}
		if err != nil {
			return time.Time{}, err
		}
	}
	result := s.decide(ctx, tx, a, phase)
	if result == nil && apply != nil {
		result = apply(tx)
	}
	if result != nil && !errors.Is(result, ErrCheckpointUnavailable) && !errors.Is(result, authz.ErrDenied) && !errors.Is(result, authz.ErrUnavailable) {
		return time.Time{}, result
	}
	if result == nil && phase == authz.CheckpointEffect && s.worker != nil {
		deadline, err = s.worker.record(ctx, tx, a, s.destination(), grantExpiry)
		if err != nil {
			return time.Time{}, err
		}
	}
	// Do not release an in-flight read whose lifetime elapsed while the
	// envelope was being checked or the receipt was being written.
	if result == nil && phase == authz.CheckpointEffect && a.action != authz.PurgeExpiredCheckpoint {
		var live bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM offline_checkpoints
            WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3 AND envelope IS NOT NULL
            AND (expires_at IS NULL OR expires_at>clock_timestamp()))`, t.IsolationDomainID, t.SessionID, t.CheckpointID).Scan(&live); err != nil {
			return time.Time{}, err
		}
		if !live {
			return time.Time{}, ErrCheckpointUnavailable
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return time.Time{}, err
	}
	return deadline, result
}

func (s *OfflineCheckpointStore) decide(ctx context.Context, tx pgx.Tx, a checkpointAttempt, phase authz.CheckpointPhase) error {
	t := a.target
	resolve := s.policy
	if a.action == authz.ReplaceOfflineOwner {
		resolve = s.ownerPolicy
	}
	if a.action == authz.RecoverHostedCheckpoint {
		resolve = s.hostPolicy
	}
	policy := resolve(ctx, t)
	outcome, descriptor := policy.DecideOnHost(ctx, a.actor, t, a.action, phase, a.route, a.localHost)
	_, err := tx.Exec(ctx, `INSERT INTO offline_checkpoint_decisions
		(isolation_domain_id,session_id,checkpoint_id,correlation_id,phase,action,actor_id,actor_kind,policy_contract,policy_set_id,policy_digest,outcome,source_host,destination_host,local_host)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,nullif($10,''),nullif($11,''),$12,nullif($13,''),nullif($14,''),nullif($15,''))`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, a.correlation, phase, a.action, a.actor.ID(), a.actor.Kind(), a.action.Contract(), descriptor.PolicySetID, descriptor.Digest, outcome, a.route.Source, a.route.Destination, a.localHost)
	if err != nil {
		return err
	}
	return checkpointDecisionError(outcome)
}

func checkpointDecisionError(outcome authz.Outcome) error {
	switch outcome {
	case authz.OutcomeAllowed:
		return nil
	case authz.OutcomeDenied:
		return authz.ErrDenied
	default:
		return authz.ErrUnavailable
	}
}

func (a checkpointAttempt) associatedData(binding [32]byte) ([]byte, error) {
	if binding == ([32]byte{}) {
		return nil, authz.ErrInvalid
	}
	// Omit unselected fields to preserve older vaults. Both hosts authenticate the
	// same route, even when they share the checkpoint key.
	var route *authz.HostRoute
	if a.action.Contract() == authz.HostedCheckpointContract {
		route = &a.route
	}
	return json.Marshal(struct {
		Version    string
		Target     authz.CheckpointTarget
		Binding    [32]byte
		Route      *authz.HostRoute      `json:",omitempty"`
		Invocation *checkpointInvocation `json:",omitempty"`
	}{a.action.Contract(), a.target, binding, route, a.invocation})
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
	if s.hosted() {
		action = authz.SaveHostedCheckpoint
	} else if s.NativeHistoryEnabled() {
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
	if action == authz.SaveWorkspaceCheckpoint || action == authz.SaveHistoryCheckpoint || action == authz.SaveHostedCheckpoint {
		limit = workspace.MaximumCheckpointBytes
	}
	if len(plain) == 0 || len(plain) > limit {
		return authz.ErrInvalid
	}
	aad, err := attempt.associatedData(binding)
	if err != nil {
		return err
	}
	return s.authorize(ctx, attempt, authz.CheckpointEffect, func(tx pgx.Tx) error {
		return s.writeCheckpoint(ctx, tx, attempt, aad, plain)
	})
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
	if action == authz.RestoreHostedCheckpoint && (!staged || s.destination()) {
		return nil, "", ErrCheckpointUnavailable
	}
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
		var hostBinding, witness []byte
		if action == authz.RestoreHostedCheckpoint {
			hostBinding, witness = binding[:], attempt.route.WitnessKey[:]
		}
		result, err := tx.Exec(ctx, `INSERT INTO offline_checkpoint_consumptions
		(isolation_domain_id,session_id,checkpoint_id,correlation_id,staged_startup,host_binding,host_witness)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`,
			target.IsolationDomainID, target.SessionID, target.CheckpointID, attempt.correlation, staged, hostBinding, witness)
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
