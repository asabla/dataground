package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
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

// WorkspaceStorage requires separate authority for copying synthetic files.
type WorkspaceStorage interface {
	NativeHistoryEnabled() bool
	CheckpointHostID() string
	WorkspaceStartupStore
	followupStore
	ReconcileRelocatedFollowup(context.Context, authz.FollowupTarget, []byte, [32]byte) (string, error)
	ReconcileRecordedFollowup(context.Context, authz.FollowupTarget, []byte, [32]byte) (string, error)
	ReconcileFollowup(context.Context, authz.FollowupTarget, []byte, func(context.Context) ([32]byte, error)) (string, error)
	SaveWorkspaceCheckpoint(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, []byte, error)) error
	ConsumeWorkspaceCheckpoint(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error)) ([]byte, error)
}

// An ambiguous save can be retried only through its original vault.
// A replacement supervisor opens a new vault solely for restoration.
type OfflineVault struct {
	save     func(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, []byte, error)) error
	consume  func(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error)) ([]byte, error)
	startup  WorkspaceStartupStore
	followup WorkspaceStorage
	history  bool
	hostID   string
}

func NewOfflineVault(storage OfflineStorage) *OfflineVault {
	if storage == nil {
		return nil
	}
	return &OfflineVault{save: storage.Save, consume: storage.Consume}
}

func NewWorkspaceVault(storage WorkspaceStorage) *OfflineVault {
	if storage == nil {
		return nil
	}
	vault := &OfflineVault{save: storage.SaveWorkspaceCheckpoint, consume: storage.ConsumeWorkspaceCheckpoint, startup: storage, history: storage.NativeHistoryEnabled(), hostID: storage.CheckpointHostID()}
	if storage.InvocationRecoveryBound() {
		vault.followup = storage
	}
	return vault
}

type checkpointClaim struct {
	id    string
	vault *OfflineVault
}

type savedContinuation struct {
	Rollout     *rolloutReceipt `json:",omitempty"`
	Thread      string          `json:",omitempty"`
	ArchiveOnly bool            `json:",omitempty"`
	History     [32]byte
	Turns       int
}

func (state *offlineContinuation) metadata() savedContinuation {
	saved := savedContinuation{ArchiveOnly: state.archiveOnly, History: state.history, Turns: state.turns}
	// Older readers also require a thread ID before they can resume.
	if !state.archiveOnly {
		saved.Thread = state.thread
	}
	return saved
}

// OfflineWorkspaceDigest requires an inactive, private workspace. Keep other
// writers excluded through save or restore. Never accept a caller's digest
// alone as evidence that the workspace still contains the original files.
func OfflineWorkspaceDigest(ctx context.Context, workingDir string) ([32]byte, error) {
	snapshot, err := captureWorkspace(ctx, workingDir)
	if err != nil {
		return [32]byte{}, err
	}
	defer snapshot.Discard()
	raw, ok := strings.CutPrefix(snapshot.Receipt().ArchiveDigest, "sha256:")
	digest, err := hex.DecodeString(raw)
	if !ok || err != nil || len(digest) != sha256.Size {
		return [32]byte{}, ErrCheckpoint
	}
	return [32]byte(digest), nil
}

func captureWorkspace(ctx context.Context, dir string) (*workspace.Snapshot, error) {
	if ctx == nil || !validWorkingDirectory(dir) || filepath.Base(dir) != "workspace" {
		return nil, ErrCheckpoint
	}
	parent := filepath.Dir(dir)
	snapshot, err := workspace.Capture(ctx, parent)
	if err != nil {
		return nil, ErrCheckpoint
	}
	if _, err := snapshot.Verify(ctx, parent); err != nil {
		snapshot.Discard()
		return nil, ErrCheckpoint
	}
	return snapshot, nil
}

func (s OfflineScope) archiveDigest() string {
	return "sha256:" + hex.EncodeToString(s.WorkspaceDigest[:])
}

func (s OfflineScope) binding(ctx context.Context) ([32]byte, error) {
	actual, err := OfflineWorkspaceDigest(ctx, s.WorkingDir)
	if err != nil || actual != s.WorkspaceDigest {
		return [32]byte{}, ErrCheckpoint
	}
	return s.scopeDigest()
}

func (s OfflineScope) scopeDigest() ([32]byte, error) {
	if !validWorkingDirectory(s.WorkingDir) || filepath.Base(s.WorkingDir) != "workspace" || s.WorkspaceDigest == ([32]byte{}) || s.RuntimeDigest == ([32]byte{}) {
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
	if ctx == nil || state == nil || v == nil || v.save == nil || !state.scope.target(id).Valid() {
		return ErrCheckpoint
	}
	if state.archiveOnly && (!v.history || v.hostID == "") {
		return ErrCheckpoint
	}
	return v.save(ctx, state.scope.target(id), credential, func(ctx context.Context) ([32]byte, []byte, error) {
		if v.startup != nil && !canonicalParent(state.scope.WorkingDir) {
			return [32]byte{}, nil, ErrCheckpoint
		}
		snapshot, err := captureWorkspace(ctx, state.scope.WorkingDir)
		if err != nil {
			return [32]byte{}, nil, err
		}
		defer snapshot.Discard()
		if snapshot.Receipt().ArchiveDigest != state.scope.archiveDigest() {
			return [32]byte{}, nil, ErrCheckpoint
		}
		binding, err := state.scope.scopeDigest()
		if err != nil {
			return [32]byte{}, nil, err
		}
		claim := checkpointClaim{id: id, vault: v}
		if !state.claim.CompareAndSwap(nil, &claim) && *state.claim.Load() != claim {
			return [32]byte{}, nil, ErrCheckpoint
		}
		saved := state.metadata()
		var prefix []byte
		if v.history {
			prefix, saved.Rollout, err = state.historyPrefix(ctx)
			if err != nil {
				return [32]byte{}, nil, err
			}
			defer clear(prefix)
		}
		data, err := json.Marshal(saved)
		if err != nil || v.startup == nil {
			return binding, data, err
		}
		defer clear(data)
		frame, err := snapshot.CheckpointFrameWithPrefix(ctx, data, prefix)
		return binding, frame, err
	})
}

// Restore opens a fresh transport only after authorized
// consumption. The launcher must run the pinned binary with its original
// private fixture home. Failures after consumption cannot be replayed.
func (v *OfflineVault) Restore(ctx context.Context, scope OfflineScope, id string, credential []byte, launch func(context.Context) (execution.RuntimeSession, error)) (*OfflineSession, error) {
	target := scope.target(id)
	if ctx == nil || v == nil || v.consume == nil || v.followup != nil || launch == nil || !target.Valid() {
		return nil, ErrCheckpoint
	}
	destination := workspaceDestination{scope: scope, withWorkspace: v.startup != nil, history: v.history}
	data, err := v.consume(ctx, target, credential, destination.verify)
	defer clear(data)
	if err != nil {
		return nil, err
	}
	saved, err := destination.decode(ctx, data)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	transport, err := launch(ctx)
	if err != nil {
		if transport != nil {
			_ = transport.Close()
		}
		return nil, err
	}
	return v.resumeSaved(ctx, transport, scope, saved)
}

func (v *OfflineVault) resumeSaved(ctx context.Context, transport execution.RuntimeSession, scope OfflineScope, saved savedContinuation) (*OfflineSession, error) {
	if transport == nil {
		return nil, ErrCheckpoint
	}
	if !saved.validRollout(ctx, scope, v.history) {
		_ = transport.Close()
		return nil, ErrCheckpoint
	}
	prior := &offlineContinuation{scope: scope, thread: saved.Thread, turns: saved.Turns, history: saved.History}
	session, err := openOfflineSession(ctx, transport, scope, prior)
	if err != nil {
		_ = transport.Close()
	}
	return session, err
}

func canonicalParent(dir string) bool {
	if !validWorkingDirectory(dir) || filepath.Base(dir) != "workspace" {
		return false
	}
	parent := filepath.Dir(dir)
	resolved, err := filepath.EvalSymlinks(parent)
	return err == nil && resolved == parent
}

type workspaceDestination struct {
	scope         OfflineScope
	withWorkspace bool
	history       bool
	missing       bool
}

func (r *workspaceDestination) verify(ctx context.Context) ([32]byte, error) {
	if r.withWorkspace {
		if !canonicalParent(r.scope.WorkingDir) {
			return [32]byte{}, ErrCheckpoint
		}
		if r.history {
			if _, err := os.Lstat(filepath.Join(filepath.Dir(r.scope.WorkingDir), "home")); !errors.Is(err, os.ErrNotExist) {
				return [32]byte{}, ErrCheckpoint
			}
		}
		if _, err := os.Lstat(r.scope.WorkingDir); errors.Is(err, os.ErrNotExist) {
			r.missing = true
			return r.scope.scopeDigest()
		}
	}
	return r.scope.binding(ctx)
}

func parseContinuation(data []byte) (savedContinuation, error) {
	var saved savedContinuation
	if json.Unmarshal(data, &saved) != nil || saved.ArchiveOnly || saved.Thread == "" || len(saved.Thread) > 256 || saved.Turns < 1 || saved.Turns >= maximumSessionTurns || saved.History == ([32]byte{}) {
		return savedContinuation{}, ErrCheckpoint
	}
	return saved, nil
}

func (r workspaceDestination) decode(ctx context.Context, data []byte) (savedContinuation, error) {
	if !r.withWorkspace {
		return parseContinuation(data)
	}
	metadata, archive, err := workspace.SplitCheckpoint(data)
	if err != nil {
		return savedContinuation{}, ErrCheckpoint
	}
	saved, err := parseContinuation(metadata)
	if err != nil {
		return savedContinuation{}, err
	}
	if (saved.Rollout != nil) != r.history {
		return savedContinuation{}, ErrCheckpoint
	}
	if err := r.install(ctx, archive); err != nil {
		return savedContinuation{}, err
	}
	return saved, nil
}

// Only a destination observed absent before consumption may be created.
func (r workspaceDestination) install(ctx context.Context, archive []byte) error {
	var file nativeRollout
	if r.history {
		var err error
		file, archive, err = r.scope.splitRollout(archive)
		if err != nil {
			return err
		}
	}
	snapshot, err := workspace.Inspect(archive, r.scope.archiveDigest())
	if err != nil {
		return ErrCheckpoint
	}
	defer snapshot.Discard()
	parent := filepath.Dir(r.scope.WorkingDir)
	if r.missing {
		if _, err := snapshot.Materialize(ctx, parent); err != nil {
			return ErrCheckpoint
		}
	}
	if _, err := snapshot.Verify(ctx, parent); err != nil {
		return ErrCheckpoint
	}
	if r.history {
		if err := workspace.InstallHomeFile(ctx, parent, file.name, file.data); err != nil {
			return ErrCheckpoint
		}
	}
	return nil
}
