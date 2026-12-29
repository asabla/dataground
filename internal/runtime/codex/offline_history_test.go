package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/asabla/dataground/internal/workspace"
)

func TestOfflineRolloutBoundToPrivateThread(t *testing.T) {
	ctx := t.Context()
	parent := t.TempDir()
	const id = "00000000-0000-0000-0000-000000000001"
	const name = "sessions/2026/01/02/rollout-2026-01-02T03-04-05-" + id + ".jsonl"
	scope := OfflineScope{WorkingDir: filepath.Join(parent, "workspace")}
	header, err := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{
		"id": id, "cwd": scope.WorkingDir, "cli_version": "0.117.0", "model_provider": offlineProvider,
	}})
	if err != nil {
		t.Fatal(err)
	}
	content := append(header, []byte("\n{\"type\":\"response_item\"}\n")...)
	if err := workspace.InstallHomeFile(ctx, parent, name, content); err != nil {
		t.Fatal(err)
	}
	if err := workspace.InstallHomeFile(ctx, parent, name, []byte("overwrite")); !errors.Is(err, workspace.ErrSourceExists) {
		t.Fatal("existing home replaced", err)
	}
	path := filepath.Join(parent, "home", name)
	state := offlineContinuation{scope: scope, thread: id, rollout: path}
	prefix, receipt, err := state.historyPrefix(ctx)
	if err != nil {
		t.Fatal(err)
	}
	frame := append(bytes.Clone(prefix), 123)
	file, archive, err := scope.splitRollout(frame)
	if err != nil || !bytes.Equal(file.data, content) || file.name != name || !bytes.Equal(archive, []byte{123}) {
		t.Fatal("rollout framing", err)
	}
	saved := savedContinuation{Thread: id, Rollout: receipt}
	if !saved.validRollout(ctx, scope, true) || saved.validRollout(ctx, scope, false) {
		t.Fatal("history mode mismatch")
	}
	other := scope
	other.WorkingDir += "-other"
	if _, _, err := other.splitRollout(frame); err == nil {
		t.Fatal("accepted other workspace")
	}
	for _, bad := range [][]byte{nil, {255, 255, 255, 255}, prefix, bytes.Replace(frame, []byte(id), []byte("other"), 1), bytes.Replace(frame, []byte("response_item"), []byte("session_meta"), 1), bytes.Replace(frame, []byte("0.117.0"), []byte("0.116.0"), 1)} {
		if _, _, err := scope.splitRollout(bad); !errors.Is(err, ErrCheckpoint) {
			t.Fatal("accepted malformed history", err)
		}
	}
	if err := os.WriteFile(path, append(content, []byte("{}\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	if saved.validRollout(ctx, scope, true) {
		t.Fatal("accepted drift after launch")
	}
	linked := filepath.Join(parent, "linked")
	if err := os.Link(path, linked); err != nil {
		t.Fatal(err)
	}
	if _, _, err := state.historyPrefix(ctx); err == nil {
		t.Fatal("accepted hard link")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linked, path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := state.historyPrefix(ctx); err == nil {
		t.Fatal("accepted symlink")
	}
}
