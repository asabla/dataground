package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/workspace"
)

// OfflineStorage is the trusted encrypted store. Save and Consume perform
// authorization before invoking the callback and again before committing.
// Consume must not release plaintext before committing single-use consumption.
type OfflineStorage interface {
	Save(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, []byte, error)) error
	Consume(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error)) ([]byte, error)
}

// An ambiguous save can be retried only through its original vault.
// A replacement supervisor opens a new vault solely for restoration.
type OfflineVault struct{ storage OfflineStorage }

func NewOfflineVault(storage OfflineStorage) *OfflineVault { return &OfflineVault{storage: storage} }

type checkpointClaim struct {
	id    string
	vault *OfflineVault
}

type savedContinuation struct {
	Thread  string
	History [32]byte
	Turns   int
}

// OfflineWorkspaceDigest requires an inactive, private workspace. Keep other
// writers excluded through save or restore. Never accept a caller's digest
// alone as evidence that the workspace still contains the original files.
func OfflineWorkspaceDigest(ctx context.Context, workingDir string) ([32]byte, error) {
	if ctx == nil || !validWorkingDirectory(workingDir) || filepath.Base(workingDir) != "workspace" {
		return [32]byte{}, ErrCheckpoint
	}
	parent := filepath.Dir(workingDir)
	snapshot, err := workspace.Capture(ctx, parent)
	if err != nil {
		return [32]byte{}, ErrCheckpoint
	}
	receipt, err := snapshot.Verify(ctx, parent)
	if err != nil {
		return [32]byte{}, ErrCheckpoint
	}
	raw, ok := strings.CutPrefix(receipt.ArchiveDigest, "sha256:")
	if !ok {
		return [32]byte{}, ErrCheckpoint
	}
	digest, err := hex.DecodeString(raw)
	if err != nil || len(digest) != sha256.Size {
		return [32]byte{}, ErrCheckpoint
	}
	return [32]byte(digest), nil
}

func (s OfflineScope) binding(ctx context.Context) ([32]byte, error) {
	actual, err := OfflineWorkspaceDigest(ctx, s.WorkingDir)
	if err != nil || actual != s.WorkspaceDigest || s.RuntimeDigest == ([32]byte{}) {
		return [32]byte{}, ErrCheckpoint
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		return [32]byte{}, ErrCheckpoint
	}
	return sha256.Sum256(encoded), nil
}

func (s OfflineScope) target(id string) authz.CheckpointTarget {
	return authz.CheckpointTarget{IsolationDomainID: s.IsolationDomainID, SessionID: s.SessionID, CheckpointID: id}
}

// Persist transfers the continuation to one durable identity. Once prepared,
// even an ambiguous save excludes local resume and saving under another ID.
// Only an identical save to the original ledger may be retried.
func (v *OfflineVault) Persist(ctx context.Context, c OfflineCheckpoint, id string, credential []byte) error {
	state := c.state
	if ctx == nil || state == nil || v == nil || v.storage == nil || !state.scope.target(id).Valid() {
		return ErrCheckpoint
	}
	return v.storage.Save(ctx, state.scope.target(id), credential, func(ctx context.Context) ([32]byte, []byte, error) {
		binding, err := state.scope.binding(ctx)
		if err != nil {
			return [32]byte{}, nil, err
		}
		claim := checkpointClaim{id: id, vault: v}
		if !state.claim.CompareAndSwap(nil, &claim) && *state.claim.Load() != claim {
			return [32]byte{}, nil, ErrCheckpoint
		}
		data, err := json.Marshal(savedContinuation{Thread: state.thread, History: state.history, Turns: state.turns})
		return binding, data, err
	})
}

// Restore opens a fresh transport only after authorized
// consumption. The launcher must run the pinned binary with its original
// private fixture home. Failures after consumption cannot be replayed.
func (v *OfflineVault) Restore(ctx context.Context, scope OfflineScope, id string, credential []byte, launch func(context.Context) (execution.RuntimeSession, error)) (*OfflineSession, error) {
	target := scope.target(id)
	if ctx == nil || v == nil || v.storage == nil || launch == nil || !target.Valid() {
		return nil, ErrCheckpoint
	}
	data, err := v.storage.Consume(ctx, target, credential, scope.binding)
	defer clear(data)
	if err != nil {
		return nil, err
	}
	var saved savedContinuation
	if json.Unmarshal(data, &saved) != nil || saved.Thread == "" || len(saved.Thread) > 256 || saved.Turns < 1 || saved.Turns >= maximumSessionTurns || saved.History == ([32]byte{}) {
		return nil, ErrCheckpoint
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	transport, err := launch(ctx)
	if err != nil {
		return nil, err
	}
	prior := &offlineContinuation{scope: scope, thread: saved.Thread, turns: saved.Turns, history: saved.History}
	session, err := openOfflineSession(ctx, transport, scope, prior)
	if err != nil && transport != nil {
		_ = transport.Close()
	}
	return session, err
}
