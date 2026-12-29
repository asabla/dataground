package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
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
	SaveWorkspaceCheckpoint(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, []byte, error)) error
	ConsumeWorkspaceCheckpoint(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error)) ([]byte, error)
}

// An ambiguous save can be retried only through its original vault.
// A replacement supervisor opens a new vault solely for restoration.
type OfflineVault struct {
	save          func(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, []byte, error)) error
	consume       func(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error)) ([]byte, error)
	withWorkspace bool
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
	return &OfflineVault{save: storage.SaveWorkspaceCheckpoint, consume: storage.ConsumeWorkspaceCheckpoint, withWorkspace: true}
}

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
	return v.save(ctx, state.scope.target(id), credential, func(ctx context.Context) ([32]byte, []byte, error) {
		if v.withWorkspace && !canonicalParent(state.scope.WorkingDir) {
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
		saved := savedContinuation{Thread: state.thread, History: state.history, Turns: state.turns}
		data, err := json.Marshal(saved)
		if err != nil || !v.withWorkspace {
			return binding, data, err
		}
		defer clear(data)
		frame, err := encodeWorkspaceCheckpoint(ctx, data, snapshot)
		return binding, frame, err
	})
}

// Restore opens a fresh transport only after authorized
// consumption. The launcher must run the pinned binary with its original
// private fixture home. Failures after consumption cannot be replayed.
func (v *OfflineVault) Restore(ctx context.Context, scope OfflineScope, id string, credential []byte, launch func(context.Context) (execution.RuntimeSession, error)) (*OfflineSession, error) {
	target := scope.target(id)
	if ctx == nil || v == nil || v.consume == nil || launch == nil || !target.Valid() {
		return nil, ErrCheckpoint
	}
	missing := false
	data, err := v.consume(ctx, target, credential, func(ctx context.Context) ([32]byte, error) {
		if v.withWorkspace {
			if !canonicalParent(scope.WorkingDir) {
				return [32]byte{}, ErrCheckpoint
			}
			if _, err := os.Lstat(scope.WorkingDir); errors.Is(err, os.ErrNotExist) {
				missing = true
				return scope.scopeDigest()
			}
		}
		return scope.binding(ctx)
	})
	defer clear(data)
	if err != nil {
		return nil, err
	}
	saved, err := decodeContinuation(ctx, scope, data, v.withWorkspace, missing)
	if err != nil {
		return nil, err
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

func canonicalParent(dir string) bool {
	if !validWorkingDirectory(dir) || filepath.Base(dir) != "workspace" {
		return false
	}
	parent := filepath.Dir(dir)
	resolved, err := filepath.EvalSymlinks(parent)
	return err == nil && resolved == parent
}

func encodeWorkspaceCheckpoint(ctx context.Context, data []byte, snapshot *workspace.Snapshot) ([]byte, error) {
	if len(data) > 4096 {
		return nil, ErrCheckpoint
	}
	var frame bytes.Buffer
	frame.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data))))
	frame.Write(data)
	if err := snapshot.WriteArchive(ctx, &frame); err != nil {
		clear(frame.Bytes())
		return nil, ErrCheckpoint
	}
	return frame.Bytes(), nil
}

// Validate the entire frame before installing anything. Only a destination
// observed absent before consumption may be created, using no-replace rename.
func decodeContinuation(ctx context.Context, scope OfflineScope, data []byte, withWorkspace, missing bool) (savedContinuation, error) {
	var saved savedContinuation
	var archive []byte
	if withWorkspace {
		if len(data) < 4 {
			return saved, ErrCheckpoint
		}
		n := binary.BigEndian.Uint32(data)
		if n > 4096 || int(n) > len(data)-4 {
			return saved, ErrCheckpoint
		}
		data, archive = data[4:4+n], data[4+n:]
	}
	if json.Unmarshal(data, &saved) != nil || saved.Thread == "" || len(saved.Thread) > 256 || saved.Turns < 1 || saved.Turns >= maximumSessionTurns || saved.History == ([32]byte{}) {
		return savedContinuation{}, ErrCheckpoint
	}
	if withWorkspace {
		snapshot, err := workspace.Inspect(archive, scope.archiveDigest())
		if err != nil {
			return savedContinuation{}, ErrCheckpoint
		}
		defer snapshot.Discard()
		parent := filepath.Dir(scope.WorkingDir)
		if missing {
			if _, err := snapshot.Materialize(ctx, parent); err != nil {
				return savedContinuation{}, ErrCheckpoint
			}
		}
		if _, err := snapshot.Verify(ctx, parent); err != nil {
			return savedContinuation{}, ErrCheckpoint
		}
	}
	return saved, nil
}
