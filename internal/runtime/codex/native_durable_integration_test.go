package codex_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
	"github.com/asabla/dataground/internal/runtime/codex"
)

// The parent retains only external configuration. Each child has its own Go
// heap, database pool and credentials. Only the native fixture sees CODEX_HOME.
type supervisorFixture struct {
	Scope           codex.OfflineScope
	CheckpointID    string
	Key, Credential [32]byte
}

func TestNativeCodexDurableCheckpoint(t *testing.T) {
	url := os.Getenv("DATAGROUND_TEST_CHECKPOINT_DATABASE_URL")
	binary := os.Getenv("DATAGROUND_TEST_CODEX_SESSION_BINARY")
	if url == "" || binary == "" {
		t.Skip("requires a disposable checkpoint database and pinned Codex binary")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	if mode := os.Getenv("DATAGROUND_CHECKPOINT_CHILD"); mode != "" {
		var fixture supervisorFixture
		if err := json.NewDecoder(os.Stdin).Decode(&fixture); err != nil {
			t.Fatal("missing supervisor fixture")
		}
		fixture.run(t, ctx, url, binary, mode)
		return
	}
	db, err := persistence.OpenSQL(ctx, url)
	if err != nil {
		t.Fatal("open disposable database")
	}
	defer db.Close()
	if err := persistence.MigrateUp(ctx, db); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(root, "workspace")
	for _, dir := range []string{workspace, filepath.Join(root, "home")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(workspace, "fixture.txt")
	write := func(content string) {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("original")
	digest, err := codex.OfflineWorkspaceDigest(ctx, workspace)
	if err != nil {
		t.Fatal(err)
	}
	fixture := supervisorFixture{CheckpointID: identity.New("cpt"), Scope: codex.OfflineScope{
		IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), WorkingDir: workspace,
		WorkspaceDigest: digest, RuntimeDigest: nativeBinaryDigest(t, binary),
	}}
	rand.Read(fixture.Key[:])
	rand.Read(fixture.Credential[:])
	input, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(input)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(mode string) {
		child := exec.CommandContext(ctx, executable, "-test.run=^TestNativeCodexDurableCheckpoint$")
		child.Env = []string{"PATH=/usr/bin:/bin", "DATAGROUND_TEST_CHECKPOINT_DATABASE_URL=" + url, "DATAGROUND_TEST_CODEX_SESSION_BINARY=" + binary, "DATAGROUND_CHECKPOINT_CHILD=" + mode}
		child.Stdin = bytes.NewReader(input)
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("supervisor %s: %v %s", mode, err, out)
		}
	}
	run("save")
	write("changed")
	run("drift")
	if got, err := os.ReadFile(path); err != nil || string(got) != "changed" {
		t.Fatal("replaced a changed workspace")
	}
	if err := os.RemoveAll(workspace); err != nil {
		t.Fatal(err)
	}
	run("restore")
	if got, err := os.ReadFile(path); err != nil || string(got) != "original" {
		t.Fatal("workspace was not reconstructed")
	}
	if err := os.RemoveAll(workspace); err != nil {
		t.Fatal(err)
	}
	run("replay")
	if _, err := os.Lstat(workspace); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("replay installed a second copy")
	}
}

func (f supervisorFixture) run(t *testing.T, ctx context.Context, url, binary, mode string) {
	pool, err := persistence.OpenPool(ctx, url)
	if err != nil {
		t.Fatal("open replacement pool")
	}
	defer pool.Close()
	target := authz.CheckpointTarget{IsolationDomainID: f.Scope.IsolationDomainID, SessionID: f.Scope.SessionID, CheckpointID: f.CheckpointID}
	actor, err := authn.NewDevelopmentAuthenticator(authn.DevelopmentConfig{BearerToken: bytes.Clone(f.Credential[:]), PrincipalID: "synthetic_owner", IsolationDomainID: target.IsolationDomainID})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := authz.NewWorkspaceCheckpointPolicy(target, "offline", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	store, err := persistence.NewOfflineCheckpointStore(persistence.NewRepository(pool), actor, func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return policy }, f.Key)
	if err != nil {
		t.Fatal(err)
	}
	vault := codex.NewWorkspaceVault(store)
	if nativeBinaryDigest(t, binary) != f.Scope.RuntimeDigest {
		t.Fatal("runtime changed")
	}
	root := filepath.Dir(f.Scope.WorkingDir)
	if mode == "save" {
		native, _, fixture := launchNativeFixture(t, ctx, binary, root)
		session, err := codex.NewOfflineSession(ctx, native, f.Scope)
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		writeSessionFixture(t, fixture, 1, "Synthetic response one.")
		turn, err := session.StartTurn(ctx, dgruntime.StartRequest{Prompt: "Synthetic turn one", Model: "gpt-5.4", WorkingDir: f.Scope.WorkingDir})
		if err != nil {
			t.Fatal(err)
		}
		observeNativeSessionTurn(t, ctx, turn)
		checkpoint, err := session.Checkpoint(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := vault.Persist(ctx, checkpoint, f.CheckpointID, f.Credential[:]); err != nil {
				t.Fatal("save", err)
			}
		}
		if _, err := codex.ResumeOfflineSession(ctx, native, f.Scope, checkpoint); !errors.Is(err, codex.ErrCheckpoint) {
			t.Fatal("local resume after persistence", err)
		}
		return
	}
	var native *nativeSessionProcess
	session, err := vault.Restore(ctx, f.Scope, f.CheckpointID, f.Credential[:], func(ctx context.Context) (execution.RuntimeSession, error) {
		native, _, _ = launchNativeFixture(t, ctx, binary, root)
		return native, nil
	})
	if mode == "drift" || mode == "replay" {
		want := codex.ErrCheckpoint
		if mode == "replay" {
			want = persistence.ErrCheckpointUnavailable
		}
		if !errors.Is(err, want) || session != nil || native != nil {
			t.Fatal("unsafe native launch", err)
		}
		return
	}
	if err != nil || mode != "restore" {
		t.Fatal("resume", err)
	}
	defer session.Close()
	native.input.mu.Lock()
	valid := native.input.resumes == 1 && native.input.threads == 0 && native.input.turns == 0
	native.input.mu.Unlock()
	if !valid {
		t.Fatal("supervisor replayed input")
	}
	writeSessionFixture(t, filepath.Join(root, "response.sse"), 2, "Synthetic response two.")
	next, err := session.StartTurn(ctx, dgruntime.StartRequest{Prompt: "Synthetic turn two", Model: "gpt-5.4", WorkingDir: f.Scope.WorkingDir})
	if err != nil {
		t.Fatal(err)
	}
	observeNativeSessionTurn(t, ctx, next)
}
