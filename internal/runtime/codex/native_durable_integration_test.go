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
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
	"github.com/asabla/dataground/internal/runtime/codex"
)

// The parent retains only external configuration. Each child has its own Go
// heap, database pool and credentials. The synthetic home is disposable.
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
	home := filepath.Join(root, "home")
	run("occupied")
	if err := os.RemoveAll(home); err != nil {
		t.Fatal(err)
	}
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
	if _, err := os.Lstat(filepath.Join(home, "private-canary")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unrelated home file restored")
	}
	if err := os.RemoveAll(home); err != nil {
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
	policy, err := authz.NewHistoryCheckpointPolicy(target, "offline", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	store, err := persistence.NewOfflineCheckpointStore(persistence.NewRepository(pool), actor, func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return policy }, f.Key)
	if err != nil {
		t.Fatal(err)
	}
	vault := codex.NewWorkspaceVault(store.WithNativeHistory())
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
		if err := os.WriteFile(filepath.Join(root, "home", "private-canary"), []byte("synthetic"), 0600); err != nil {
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
	launcher := &lostLaunchReply{t: t, binary: binary, root: root}
	session, err := vault.StartWorkspaceRestore(ctx, f.Scope, f.CheckpointID, f.Credential[:], launcher)
	if mode == "occupied" || mode == "drift" || mode == "replay" {
		want := codex.ErrCheckpoint
		if mode == "replay" {
			want = persistence.ErrCheckpointUnavailable
		}
		if !errors.Is(err, want) || session != nil || launcher.launches != 0 {
			t.Fatal("unsafe native launch", err)
		}
		return
	}
	if !errors.Is(err, codex.ErrStartupUnconfirmed) || session != nil || mode != "restore" || launcher.launches != 1 {
		t.Fatal("ambiguous launch", err)
	}
	// Only the fixture launcher retains the unused native process. The
	// replacement has to find the launch through another database connection.
	pool.Close()
	replacement, err := persistence.OpenPool(ctx, url)
	if err != nil {
		t.Fatal("open observing pool")
	}
	defer replacement.Close()
	observer, err := persistence.NewOfflineCheckpointStore(persistence.NewRepository(replacement), actor, func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return policy }, f.Key)
	if err != nil {
		t.Fatal(err)
	}
	fresh := codex.NewWorkspaceVault(observer.WithNativeHistory())
	if retry, err := fresh.StartWorkspaceRestore(ctx, f.Scope, f.CheckpointID, f.Credential[:], launcher); retry != nil || !errors.Is(err, codex.ErrCheckpoint) {
		t.Fatal("retried ambiguous native launch", err)
	}
	session, err = fresh.ObserveWorkspaceRestore(ctx, f.Scope, f.CheckpointID, f.Credential[:], launcher)
	if err != nil {
		t.Fatal("attach observed native process", err)
	}
	defer session.Close()
	if replay, err := fresh.ObserveWorkspaceRestore(ctx, f.Scope, f.CheckpointID, f.Credential[:], launcher); replay != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("replayed native attachment", err)
	}
	if launcher.launches != 1 || launcher.takes != 1 {
		t.Fatal("repeated process acquisition")
	}
	native := launcher.native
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

type lostLaunchReply struct {
	t               *testing.T
	binary, root    string
	native          *nativeSessionProcess
	ref             codex.OfflineLaunch
	launches, takes int
}

func (l *lostLaunchReply) Launch(ctx context.Context, ref codex.OfflineLaunch) (codex.OfflineTransport, error) {
	l.launches++
	if l.launches != 1 || ref.AttemptID == "" || ref.Binding == ([32]byte{}) || !ref.Target.Valid() {
		l.t.Fatal("invalid launch")
	}
	l.native, _, _ = launchNativeFixture(l.t, ctx, l.binary, l.root)
	l.ref = ref
	return codex.OfflineTransport{}, context.DeadlineExceeded
}

func (l *lostLaunchReply) Take(_ context.Context, ref codex.OfflineLaunch) (codex.OfflineTransport, error) {
	l.takes++
	if l.takes != 1 || l.ref != ref || l.native == nil {
		l.t.Fatal("invalid transport observation")
	}
	return codex.OfflineTransport{Launch: l.ref, Session: l.native}, nil
}
