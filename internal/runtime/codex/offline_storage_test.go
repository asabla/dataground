package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/identity"
)

// Only the callback boundary is simulated here. PostgreSQL tests exercise
// authentication, encrypted storage and competing claims.
type lostSaveReply struct {
	writes int
}

func (s *lostSaveReply) Save(ctx context.Context, _ authz.CheckpointTarget, _ []byte, prepare func(context.Context) ([32]byte, []byte, error)) error {
	_, data, err := prepare(ctx)
	defer clear(data)
	if err != nil {
		return err
	}
	s.writes++
	return context.DeadlineExceeded
}
func (*lostSaveReply) Consume(ctx context.Context, _ authz.CheckpointTarget, _ []byte, verify func(context.Context) ([32]byte, error)) ([]byte, error) {
	if _, err := verify(ctx); err != nil {
		return nil, err
	}
	return []byte("{}"), nil
}

func TestOfflineCheckpointCannotForkAfterAmbiguousSave(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	dir := filepath.Join(root, "workspace")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	digest, err := OfflineWorkspaceDigest(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	scope := OfflineScope{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), WorkingDir: dir, WorkspaceDigest: digest, RuntimeDigest: [32]byte{1}}
	checkpoint := OfflineCheckpoint{state: &offlineContinuation{scope: scope, thread: "synthetic", turns: 1, history: sha256.Sum256([]byte("synthetic"))}}
	id := identity.New("cpt")
	first, other := &lostSaveReply{}, &lostSaveReply{}
	vault := NewOfflineVault(first)
	for range 2 {
		if err := vault.Persist(ctx, checkpoint, id, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	}
	if err := vault.Persist(ctx, checkpoint, identity.New("cpt"), nil); !errors.Is(err, ErrCheckpoint) {
		t.Fatal("changed identity", err)
	}
	if err := NewOfflineVault(other).Persist(ctx, checkpoint, id, nil); !errors.Is(err, ErrCheckpoint) {
		t.Fatal("changed store", err)
	}
	if first.writes != 2 || other.writes != 0 {
		t.Fatal("forked continuation")
	}
	if err := os.WriteFile(filepath.Join(dir, "added"), []byte("change"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := vault.Persist(ctx, checkpoint, id, nil); !errors.Is(err, ErrCheckpoint) || first.writes != 2 {
		t.Fatal("workspace changed during retry", err)
	}
}

func TestOfflineCheckpointRejectsUnsafeWorkspaceAndMalformedRecovery(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "workspace")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	digest, err := OfflineWorkspaceDigest(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	scope := OfflineScope{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), WorkingDir: dir, WorkspaceDigest: digest, RuntimeDigest: [32]byte{1}}
	launch := func(context.Context) (execution.RuntimeSession, error) {
		t.Fatal("launched malformed continuation")
		return nil, nil
	}
	if _, err := NewOfflineVault(&lostSaveReply{}).Restore(ctx, scope, identity.New("cpt"), nil, launch); !errors.Is(err, ErrCheckpoint) {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := scope.binding(ctx); !errors.Is(err, ErrCheckpoint) {
		t.Fatal("executable bit drift was ignored", err)
	}
	if err := os.Link(path, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	if _, err := OfflineWorkspaceDigest(ctx, dir); !errors.Is(err, ErrCheckpoint) {
		t.Fatal("unsafe link accepted", err)
	}
}

func TestWorkspaceCheckpointReconstruction(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "workspace")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "script")
	if err := os.WriteFile(path, []byte("synthetic"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("script", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	digest, err := OfflineWorkspaceDigest(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	scope := OfflineScope{WorkingDir: dir, WorkspaceDigest: digest}
	snapshot, err := captureWorkspace(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Discard()
	saved := savedContinuation{Thread: "synthetic", History: [32]byte{1}, Turns: 1}
	metadata, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	data, err := encodeWorkspaceCheckpoint(ctx, metadata, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(data)
	if _, err := decodeContinuation(ctx, scope, data, true, false); err != nil {
		t.Fatal("intact workspace", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Clone(data)
	damaged[len(damaged)-1] ^= 1
	for _, bad := range [][]byte{nil, {255, 255, 255, 255}, data[:10], data[:4+len(metadata)], damaged} {
		if _, err := decodeContinuation(ctx, scope, bad, true, true); !errors.Is(err, ErrCheckpoint) {
			t.Fatal("accepted corrupt frame", err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := decodeContinuation(canceled, scope, data, true, true); err == nil {
		t.Fatal("ignored cancellation")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal("failed restore created a workspace", err)
	}
	if _, err := decodeContinuation(ctx, scope, data, true, true); !errors.Is(err, ErrCheckpoint) {
		t.Fatal("overwrote a concurrent destination", err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal("concurrent directory modified", err)
	}
	got, err := decodeContinuation(ctx, scope, data, true, true)
	if err != nil || got != saved {
		t.Fatal("failed to restore valid archive", err)
	}
	if actual, err := OfflineWorkspaceDigest(ctx, dir); err != nil || actual != digest {
		t.Fatal("content, link or executable intent changed", err)
	}
}
