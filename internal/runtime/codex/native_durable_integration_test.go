package codex_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	"github.com/asabla/dataground/internal/reconcile"
	dgruntime "github.com/asabla/dataground/internal/runtime"
	"github.com/asabla/dataground/internal/runtime/codex"
)

// The parent owns the replacement process. Each supervisor has its own Go
// heap, database pool and credentials. The synthetic home is disposable.
type supervisorFixture struct {
	LoseWorker               bool
	RecordedOnly             bool
	PriorRoute               authz.HostRoute
	Invocation               fixtureInvocation
	Route                    authz.HostRoute
	Host                     string
	Scope                    codex.OfflineScope
	CheckpointID             string
	Key, NextKey, Credential [32]byte
	Witness                  [ed25519.PublicKeySize]byte
}

func newSupervisorFixture(t *testing.T) (supervisorFixture, ed25519.PrivateKey) {
	t.Helper()
	fixture := supervisorFixture{CheckpointID: identity.New("cpt"), Scope: codex.OfflineScope{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses")}}
	rand.Read(fixture.Key[:])
	rand.Read(fixture.Credential[:])
	rand.Read(fixture.NextKey[:])
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	fixture.Witness = [32]byte(public)
	return fixture, private
}

func (f supervisorFixture) target() authz.CheckpointTarget {
	return authz.CheckpointTarget{IsolationDomainID: f.Scope.IsolationDomainID, SessionID: f.Scope.SessionID, CheckpointID: f.CheckpointID}
}

func signFence(t *testing.T, private ed25519.PrivateKey, fence authz.OwnerFence) [64]byte {
	t.Helper()
	message, err := fence.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)
	return [64]byte(ed25519.Sign(private, message))
}

func TestNativeCodexDurableCheckpoint(t *testing.T) {
	stage := os.Getenv("DATAGROUND_CHECKPOINT_STAGE")
	url := os.Getenv("DATAGROUND_TEST_CHECKPOINT_DATABASE_URL")
	binary := os.Getenv("DATAGROUND_TEST_CODEX_SESSION_BINARY")
	if url == "" || binary == "" {
		if stage != "" {
			t.Fatal("missing recovery container configuration")
		}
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
	var input recoveryInput
	var private ed25519.PrivateKey
	var root string
	var err error
	switch stage {
	case "":
		root, err = filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		input.Fixture, private = newSupervisorFixture(t)
		defer clear(private)
	case "victim", "recovery", "fence", "reconcile", "inflight", "retry":
		if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil || !input.Fixture.target().Valid() {
			t.Fatal("missing container fixture")
		}
		root = filepath.Join("/tmp", input.Fixture.Scope.SessionID)
		// Neither the witness nor the replacement may bootstrap missing state.
		switch stage {
		case "fence":
			input.fenceDestination(t, ctx, url)
			return
		case "retry":
			input.retryReconciliation(t, ctx, url, root)
			return
		case "reconcile", "inflight":
			if (stage == "inflight") != (input.WriteFailure != "") {
				t.Fatal("wrong recovery stage")
			}
			input.reconcileAfterLoss(t, ctx, url, binary, root)
			return
		}
		if stage == "victim" || (stage == "recovery" && input.Fixture.Host != "") {
			// Exclusive creation proves the destination did not inherit
			// the source workspace or its private home.
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
		}
	default:
		t.Fatal("unknown recovery stage")
	}
	db, err := persistence.OpenSQL(ctx, url)
	if err != nil {
		t.Fatal("open disposable database")
	}
	defer db.Close()
	if err := persistence.MigrateUp(ctx, db); err != nil {
		t.Fatal(err)
	}
	fixture := input.Fixture
	if fixture.Host != "" {
		fixture.Invocation = fixture.claimRecovery(t, ctx, url, false)
	}
	workspace := filepath.Join(root, "workspace")
	home := filepath.Join(root, "home")
	path := filepath.Join(workspace, "fixture.txt")
	if stage == "recovery" && fixture.Scope.WorkingDir != workspace {
		t.Fatal("wrong recovery workspace")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	childFor := func(mode string) *exec.Cmd {
		input, err := json.Marshal(fixture)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { clear(input) })
		child := exec.CommandContext(ctx, executable, "-test.run=^TestNativeCodexDurableCheckpoint$")
		child.Env = []string{"PATH=/usr/bin:/bin", "DATAGROUND_TEST_CHECKPOINT_DATABASE_URL=" + url, "DATAGROUND_TEST_CODEX_SESSION_BINARY=" + binary, "DATAGROUND_CHECKPOINT_CHILD=" + mode}
		child.Stdin = bytes.NewReader(input)
		return child
	}
	run := func(mode string) {
		if out, err := childFor(mode).CombinedOutput(); err != nil {
			t.Fatalf("supervisor %s: %v %s", mode, err, out)
		}
	}
	if stage != "recovery" {
		fixture.prepare(t, ctx, binary, root, run)
	}
	// Both launch acknowledgements are lost. A fresh supervisor must
	// attach to the replacement without starting another process.
	launch := func(mode string) (*codex.OfflineProcessOwner, *nativeSessionProcess) {
		t.Helper()
		var launched *nativeSessionProcess
		start := func(ctx context.Context) (execution.RuntimeSession, error) {
			if launched != nil || nativeBinaryDigest(t, binary) != fixture.Scope.RuntimeDigest {
				t.Fatal("duplicate launch or runtime drift")
			}
			launched, _, _ = launchNativeFixture(t, ctx, binary, root)
			return launched, nil
		}
		var owner *codex.OfflineProcessOwner
		var err error
		if fixture.Host != "" {
			owner, err = codex.NewHostedProcessOwner(fixture.Scope, fixture.CheckpointID, fixture.Route, fixture.Host, start)
		} else {
			owner, err = codex.NewOfflineProcessOwner(fixture.Scope, fixture.CheckpointID, start)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = owner.Close() })
		serveSupervisor(t, ctx, owner, childFor(mode), "lost-launch")
		if launched == nil {
			t.Fatal("missing launch")
		}
		select {
		case <-launched.done:
			t.Fatal("native transport did not survive launcher loss")
		default:
		}
		return owner, launched
	}
	if stage != "recovery" {
		first, unused := launch("restore")
		run("unconfirmed")
		unused.input.mu.Lock()
		untouched := unused.input.initializations == 0 && unused.input.resumes == 0 && unused.input.threads == 0 && unused.input.turns == 0
		unused.input.mu.Unlock()
		if !untouched {
			t.Fatal("first owner sent native input")
		}
		if stage == "victim" {
			awaitContainerLoss(t, ctx, fixture.Scope, first, unused)
			return
		}
		stopped, err := first.Retire()
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-unused.done:
		case <-ctx.Done():
			t.Fatal("unconfirmed shutdown")
		}
		input.Fence = authz.OwnerFence{Target: stopped.Target, AttemptID: stopped.AttemptID, Binding: stopped.Binding}
		input.Signature = signFence(t, private, input.Fence)
	} else {
		// A fresh supervisor cannot replace even a dead owner before import.
		run("unconfirmed")
	}
	pool, err := persistence.OpenPool(ctx, url)
	if err != nil {
		t.Fatal("open witness pool")
	}
	repo := persistence.NewRepository(pool)
	if fixture.Host != "" {
		err = repo.RecordHostFence(ctx, fixture.target(), fixture.Route, input.Fence, input.Signature)
	} else {
		err = repo.RecordOfflineOwnerFence(ctx, fixture.target(), fixture.Witness, input.Fence, input.Signature)
	}
	pool.Close()
	if err != nil {
		t.Fatal("record owner stop", err)
	}
	if fixture.Host == "" {
		run("fenced")
	}
	run("denied")
	if fixture.Host != "" {
		for _, dir := range []string{home, workspace} {
			if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unauthorized installation")
			}
		}
	}
	owner, launched := launch("replace")
	run("stale")
	fault := ""
	reads := 2
	if fixture.Host != "" {
		observer, err := persistence.OpenPool(ctx, url)
		if err != nil {
			t.Fatal("owner pool unavailable")
		}
		defer observer.Close()
		var writer codex.FollowupObservationWriter = persistence.NewRepository(observer)
		if input.CrashAt != "" {
			writer = &captureBarrier{point: input.CrashAt, writer: writer, process: launched}
		}
		if err := owner.WatchFollowup(fixture.followupTarget(t), writer); err != nil {
			t.Fatal(err)
		}
	}
	if fixture.LoseWorker {
		fault = "lost-worker"
		reads = 1
	}
	serveSupervisor(t, ctx, owner, childFor("observe"), fault)
	launched.input.mu.Lock()
	valid := launched.input.initializations == 1 && launched.input.resumes == 1 && launched.input.threads == 0 && launched.input.turns == 1 && launched.input.loaded == 1 && launched.input.reads == reads
	launched.input.mu.Unlock()
	if !valid {
		t.Fatal("native input replay or duplicate resume")
	}
	select {
	case <-launched.done:
	default:
		t.Fatal("native process still running")
	}
	if fixture.LoseWorker {
		fixture.Invocation = fixture.claimRecovery(t, ctx, url, true)
		run("reconciled")
		run("reconciled")
	}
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
	var receipts int
	action := authz.ReplaceOfflineOwner
	if fixture.Host != "" {
		action = authz.RecoverHostedCheckpoint
	}
	err = db.QueryRowContext(ctx, `SELECT count(*) FROM offline_owner_replacements r
      JOIN offline_owner_fences f USING(isolation_domain_id,session_id,checkpoint_id,prior_attempt,witness_key)
      JOIN offline_checkpoint_consumptions c USING(isolation_domain_id,session_id,checkpoint_id)
      JOIN offline_checkpoint_attachments a USING(isolation_domain_id,session_id,checkpoint_id)
      JOIN offline_checkpoint_decisions d ON (d.isolation_domain_id,d.session_id,d.checkpoint_id,d.correlation_id,d.phase)
        =(r.isolation_domain_id,r.session_id,r.checkpoint_id,r.correlation_id,r.phase)
      WHERE r.isolation_domain_id=$1 AND r.session_id=$2 AND r.checkpoint_id=$3 AND r.prior_attempt=$4
        AND c.correlation_id=r.prior_attempt AND d.action=$5 AND d.outcome='allowed' AND d.actor_id='synthetic_owner'`,
		fixture.Scope.IsolationDomainID, fixture.Scope.SessionID, fixture.CheckpointID, input.Fence.AttemptID, action).Scan(&receipts)
	if err != nil || receipts != 1 {
		t.Fatal("missing scoped recovery history", err)
	}
	if _, err := os.Lstat(workspace); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("replay installed a second copy")
	}
}

func (f *supervisorFixture) prepare(t *testing.T, ctx context.Context, binary, root string, run func(string)) {
	t.Helper()
	workspace := filepath.Join(root, "workspace")
	home := filepath.Join(root, "home")
	path := filepath.Join(workspace, "fixture.txt")
	for _, dir := range []string{workspace, home} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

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
	f.Scope.WorkingDir = workspace
	f.Scope.WorkspaceDigest = digest
	f.Scope.RuntimeDigest = nativeBinaryDigest(t, binary)
	run("save")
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
}

func (f supervisorFixture) run(t *testing.T, ctx context.Context, url, binary, mode string) {
	pool, err := persistence.OpenPool(ctx, url)
	if err != nil {
		t.Fatal("open replacement pool")
	}
	defer pool.Close()
	vault := f.vault(t, pool, mode)
	if mode == "pending" || mode == "reconciled" {
		f.assertReconciliation(t, ctx, pool, vault, mode, f.Invocation.Claim.FencingToken)
		return
	}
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
	var launcher codex.OfflineLauncher = rejectLauncher{t}
	if mode == "restore" || mode == "replace" || mode == "observe" {
		response := os.NewFile(4, "response")
		if mode == "observe" {
			response = dropResumeReply(t, response, func() bool {
				if f.Host == "" {
					return true
				}
				if !f.waitForRenewal(ctx, pool) {
					return false
				}
				if f.LoseWorker {
					// Drop the worker before its adapter can see the real terminal frame.
					os.Exit(lostWorkerExit)
				}
				return true
			})
		}
		launcher = codex.NewOfflinePipeLauncher(os.NewFile(3, "request"), response, os.NewFile(5, "exit"))
	}
	if mode != "observe" {
		f.expectStartupFailure(t, ctx, mode, vault, launcher)
		return
	}
	retryStart := vault.StartWorkspaceRestore
	if f.Host != "" {
		retryStart = vault.RecoverOnHost
	}
	if retry, err := retryStart(ctx, f.Scope, f.CheckpointID, f.Credential[:], rejectLauncher{t}); retry != nil || !errors.Is(err, codex.ErrCheckpoint) {
		t.Fatal("retried ambiguous native launch", err)
	}
	session, err := vault.ObserveWorkspaceRestore(ctx, f.Scope, f.CheckpointID, f.Credential[:], launcher)
	if err != nil {
		t.Fatal("attach observed native process", err)
	}
	defer session.Close()
	if replay, err := vault.ObserveWorkspaceRestore(ctx, f.Scope, f.CheckpointID, f.Credential[:], rejectLauncher{t}); replay != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("replayed native attachment", err)
	}
	writeSessionFixture(t, filepath.Join(root, "response.sse"), 2, "Synthetic response two.")
	if f.Host != "" {
		f.runFollowup(t, ctx, pool, session)
	} else {
		next, err := session.StartTurn(ctx, dgruntime.StartRequest{Prompt: "Synthetic turn two", Model: "gpt-5.4", WorkingDir: f.Scope.WorkingDir})
		if err != nil {
			t.Fatal(err)
		}
		observeNativeSessionTurn(t, ctx, next)
	}
	// A close alone does not wait for the owner to confirm native exit.
	// Require that proof before committing the next generation.
	checkpoint, err := session.Checkpoint(ctx)
	if err != nil {
		t.Fatal("checkpoint after recovery", err)
	}
	f.CheckpointID = identity.New("cpt")
	if f.Host != "" {
		f.Route = authz.HostRoute{Source: f.Host, Destination: identity.New("hst"), WitnessKey: f.Witness}
	}
	target := f.target()
	vault = f.vault(t, pool, "next")
	if err := vault.Persist(ctx, checkpoint, target.CheckpointID, f.Credential[:]); err != nil {
		t.Fatal("persist after recovery", err)
	}
	var generation int64
	if err := pool.QueryRow(ctx, `SELECT key_generation FROM offline_checkpoints
        WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3`, target.IsolationDomainID, target.SessionID, target.CheckpointID).Scan(&generation); err != nil || generation != 2 {
		t.Fatal("missing rotated checkpoint", err)
	}
}

func (f supervisorFixture) vault(t *testing.T, pool *pgxpool.Pool, mode string) *codex.OfflineVault {
	t.Helper()
	target := f.target()
	actor, err := authn.NewDevelopmentAuthenticator(authn.DevelopmentConfig{BearerToken: bytes.Clone(f.Credential[:]), PrincipalID: "synthetic_owner", IsolationDomainID: target.IsolationDomainID})
	if err != nil {
		t.Fatal(err)
	}
	newPolicy := authz.NewHistoryCheckpointPolicy
	if f.Host != "" {
		newPolicy = authz.NewHostedCheckpointPolicy
	}
	access := `permit(principal,action,resource);`
	if mode == "next" {
		save := authz.SaveHistoryCheckpoint
		if f.Host != "" {
			save = authz.SaveHostedCheckpoint
		}
		access = `permit(principal,action == DataGround::Action::"` + string(save) + `",resource);`
	}
	policy, err := newPolicy(target, "offline", []byte(access))
	if err != nil {
		t.Fatal(err)
	}
	ring := persistence.CheckpointKeyring{Active: 1, Keys: map[int64][32]byte{1: f.Key}, Retention: time.Hour}
	if mode != "save" {
		ring.Active = 2
		ring.Keys[2] = f.NextKey
	}
	store, err := persistence.NewRotatingCheckpointStore(persistence.NewRepository(pool), actor, func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return policy }, ring)
	if err != nil {
		t.Fatal(err)
	}
	source := `permit(principal == DataGround::User::"synthetic_owner",action == DataGround::Action::"replaceOfflineOwner",resource)`
	newRecovery := authz.NewOwnerRecoveryPolicy
	if f.Host != "" {
		newRecovery = authz.NewHostRecoveryPolicy
		source = `permit(principal == DataGround::User::"synthetic_owner",action == DataGround::Action::"recoverHostedCheckpoint",resource) when {context.hostID==context.destinationHostID}`
	}
	if mode == "denied" {
		source += ` when {context.phase == "entry"}`
	}
	recovery, err := newRecovery(target, "recovery", []byte(source+";"))
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return recovery }
	if f.Host != "" {
		store, err = store.WithHostRecovery(f.Route, f.Host, resolve)
		if err == nil && mode == "observe" {
			store, err = store.WithFollowupPolicy(f.reviewFollowup(t))
		}
		if err == nil && (mode == "pending" || mode == "reconciled") {
			newPolicy, action := authz.NewFollowupReconciliationPolicy, "reconcileRecoveredTurn"
			switch {
			case f.PriorRoute.Valid():
				action = "reconcileRelocatedTurn"
				newPolicy = func(target authz.FollowupTarget, id string, source []byte) (*authz.FollowupPolicy, error) {
					return authz.NewRelocatedFollowupPolicy(target, f.Route, id, source)
				}
			case f.RecordedOnly:
				newPolicy, action = authz.NewRecordedFollowupPolicy, "reconcileRecordedTurn"
			}
			policy, policyErr := newPolicy(f.followupTarget(t), "reconcile", []byte(`permit(principal == DataGround::User::"synthetic_owner",action == DataGround::Action::"`+action+`",resource);`))
			if policyErr != nil {
				t.Fatal(policyErr)
			}
			store, err = store.WithFollowupReconciliationPolicy(func(context.Context, authz.CheckpointTarget, string) *authz.FollowupPolicy { return policy })
		}
		if err != nil {
			t.Fatal(err)
		}
	} else {
		store = store.WithNativeHistory().WithOwnerRecovery(resolve, f.Witness)
	}

	if f.Host != "" && mode != "next" {
		worker := reconcile.SyntheticRecoveryWorker{Scope: f.Invocation.Scope, Readiness: func(ctx context.Context) error {
			if nativeBinaryDigest(t, os.Getenv("DATAGROUND_TEST_CODEX_SESSION_BINARY")) != f.Scope.RuntimeDigest {
				return codex.ErrCheckpoint
			}
			return ctx.Err()
		}}
		vault, err := worker.Vault(store, f.Invocation.Claim, f.Invocation.Effect, target)
		if err != nil {
			t.Fatal(err)
		}
		return vault
	}
	return codex.NewWorkspaceVault(store)
}

func (f supervisorFixture) expectStartupFailure(t *testing.T, ctx context.Context, mode string, vault *codex.OfflineVault, launcher codex.OfflineLauncher) {
	t.Helper()
	switch mode {
	case "fenced":
		if session, err := vault.ObserveWorkspaceRestore(ctx, f.Scope, f.CheckpointID, f.Credential[:], launcher); session != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
			t.Fatal("retired owner remained observable", err)
		}
		return
	case "unconfirmed", "denied", "replace", "stale":
		replace := vault.ReplaceStoppedOwner
		want := persistence.ErrCheckpointUnavailable
		if f.Host != "" {
			replace = vault.RecoverOnHost
			if f.Host == f.Route.Source {
				want = authz.ErrInvalid
			}
			if mode == "stale" {
				want = codex.ErrCheckpoint
			}
		}
		session, err := replace(ctx, f.Scope, f.CheckpointID, f.Credential[:], launcher)
		if mode == "denied" {
			want = authz.ErrDenied
		}
		if mode == "replace" {
			want = codex.ErrStartupUnconfirmed
		}
		if session != nil || !errors.Is(err, want) {
			t.Fatal("unexpected owner replacement result", err)
		}
		return
	}

	begin := vault.StartWorkspaceRestore
	if f.Host != "" && mode == "replay" {
		begin = vault.RecoverOnHost
	}
	session, err := begin(ctx, f.Scope, f.CheckpointID, f.Credential[:], launcher)
	want := codex.ErrCheckpoint
	switch mode {
	case "replay":
		want = persistence.ErrCheckpointUnavailable
	case "restore":
		want = codex.ErrStartupUnconfirmed
	case "occupied", "drift":
	default:
		t.Fatal("unknown fixture mode")
	}
	if !errors.Is(err, want) || session != nil {
		t.Fatal("unexpected startup result", err)
	}
}

type rejectLauncher struct{ t *testing.T }

func (l rejectLauncher) Launch(context.Context, codex.OfflineLaunch) (codex.OfflineTransport, error) {
	l.t.Fatal("unexpected launch")
	return codex.OfflineTransport{}, nil
}

func (l rejectLauncher) Take(context.Context, codex.OfflineLaunch) (codex.OfflineTransport, error) {
	l.t.Fatal("unexpected attachment")
	return codex.OfflineTransport{}, nil
}

const lostWorkerExit = 76

func serveSupervisor(t *testing.T, ctx context.Context, owner *codex.OfflineProcessOwner, cmd *exec.Cmd, fault string) {
	loseReply := fault == "lost-launch"
	t.Helper()
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		return r, w
	}
	request, send := pipe()
	receive, reply := pipe()
	wait, exit := pipe()
	cmd.ExtraFiles = []*os.File{send, receive, wait}
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = send.Close()
	_ = receive.Close()
	_ = wait.Close()
	if loseReply {
		_ = reply.Close()
	}
	err := owner.Serve(ctx, request, reply, exit)
	childErr := cmd.Wait()
	if fault == "lost-worker" {
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != lostWorkerExit {
			t.Fatal("worker loss not injected", childErr, log.String())
		}
		return
	}
	if childErr != nil {
		t.Fatal("supervisor failed", childErr, log.String())
	}
	if (loseReply && !errors.Is(err, codex.ErrStartupUnconfirmed)) || (!loseReply && err != nil) {
		t.Fatal("owner failed", err)
	}
}

// Lose exactly the supervisor's copy after the independent owner has received
// the real response. Preserve all notifications and subsequent read replies.
func dropResumeReply(t *testing.T, source *os.File, releaseCompletion func() bool) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer source.Close()
		defer w.Close()
		if _, err := io.CopyN(w, source, 1); err != nil {
			return
		}
		scanner := bufio.NewScanner(source)
		scanner.Buffer(make([]byte, 64<<10), 8<<20)
		dropped := false
		for scanner.Scan() {
			if !dropped {
				var response struct {
					Result struct{ Thread json.RawMessage }
				}
				if json.Unmarshal(scanner.Bytes(), &response) == nil && len(response.Result.Thread) > 0 {
					dropped = true
					continue
				}
			}
			var frame struct{ Method string }
			if json.Unmarshal(scanner.Bytes(), &frame) == nil && frame.Method == "turn/completed" && !releaseCompletion() {
				return
			}
			if _, err := w.Write(append(scanner.Bytes(), '\n')); err != nil {
				return
			}
		}
	}()
	return r
}
