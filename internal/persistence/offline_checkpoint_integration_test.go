package persistence_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
)

type checkpointFixture struct {
	pool     *pgxpool.Pool
	target   authz.CheckpointTarget
	accounts steeringAccounts
	key      [32]byte
	policy   *authz.CheckpointPolicy
}

func newCheckpointFixture(t *testing.T) *checkpointFixture {
	t.Helper()
	pool := resetOperatorAuditDatabase(t, t.Context())
	t.Cleanup(pool.Close)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, "TRUNCATE offline_checkpoint_decisions CASCADE"); err != nil {
			t.Error(err)
		}
	})
	target := authz.CheckpointTarget{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), CheckpointID: identity.New("cpt")}
	f := &checkpointFixture{pool: pool, target: target, accounts: steeringAccounts{"owner": steeringPrincipal(t, target.IsolationDomainID)}}
	rand.Read(f.key[:])
	f.setPolicy(t, `permit(principal,action,resource);`)
	return f
}

func (f *checkpointFixture) setPolicy(t *testing.T, source string) {
	t.Helper()
	policy, err := authz.NewCheckpointPolicy(f.target, "fixture", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	f.policy = policy
}

func (f *checkpointFixture) store(t *testing.T, pool *pgxpool.Pool) *persistence.OfflineCheckpointStore {
	t.Helper()
	store, err := persistence.NewOfflineCheckpointStore(persistence.NewRepository(pool), f.accounts, func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return f.policy }, f.key)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

const privateCheckpoint = "private-native-thread-canary"

func prepareCheckpoint(context.Context) ([32]byte, []byte, error) {
	return [32]byte{1}, []byte(privateCheckpoint), nil
}
func verifyCheckpoint(context.Context) ([32]byte, error) { return [32]byte{1}, nil }

func TestOfflineCheckpointRestoresOnceAcrossRepositories(t *testing.T) {
	f := newCheckpointFixture(t)
	ctx := t.Context()
	token := []byte("owner")
	store := f.store(t, f.pool)
	for range 2 {
		if err := store.Save(ctx, f.target, token, prepareCheckpoint); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Save(ctx, f.target, token, func(context.Context) ([32]byte, []byte, error) { return [32]byte{1}, []byte("replacement"), nil }); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("overwrote an immutable checkpoint", err)
	}
	var envelope []byte
	if err := f.pool.QueryRow(ctx, `SELECT envelope FROM offline_checkpoints`).Scan(&envelope); err != nil || len(envelope) != len(privateCheckpoint)+28 || bytes.Contains(envelope, []byte(privateCheckpoint)) {
		t.Fatal("unexpected checkpoint envelope", err)
	}
	other, err := persistence.OpenPool(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	restart := f.store(t, other)
	type attempt struct {
		plain []byte
		err   error
	}
	results := make(chan attempt, 2)
	start := make(chan struct{})
	for _, candidate := range []*persistence.OfflineCheckpointStore{store, restart} {
		go func() {
			<-start
			plain, err := candidate.Consume(ctx, f.target, token, verifyCheckpoint)
			results <- attempt{plain, err}
		}()
	}
	close(start)
	win, lose := <-results, <-results
	if win.err != nil {
		win, lose = lose, win
	}
	if win.err != nil || string(win.plain) != privateCheckpoint || !errors.Is(lose.err, persistence.ErrCheckpointUnavailable) || lose.plain != nil {
		t.Fatal("expected exactly one successful restore", win.err, lose.err)
	}
	if err := restart.Save(ctx, f.target, token, prepareCheckpoint); err != nil {
		t.Fatal(err)
	}
	if plain, err := restart.Consume(ctx, f.target, token, verifyCheckpoint); !errors.Is(err, persistence.ErrCheckpointUnavailable) || plain != nil {
		t.Fatal("save replay reissued restore authority", err)
	}
	var count int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM offline_checkpoint_consumptions c
 JOIN offline_checkpoint_decisions d USING (isolation_domain_id,session_id,checkpoint_id,correlation_id)
 JOIN authentication_attempts a USING (isolation_domain_id,correlation_id)
 WHERE d.outcome='allowed' AND d.action='restoreCheckpoint' AND d.actor_id=a.principal_id AND a.outcome='authenticated'`).Scan(&count); err != nil || count != 2 {
		t.Fatal("missing authenticated decision pair", err)
	}
	for _, table := range []string{"offline_checkpoint_decisions", "offline_checkpoints", "offline_checkpoint_consumptions"} {
		if _, err := f.pool.Exec(ctx, "DELETE FROM "+table); err == nil {
			t.Fatal("mutable checkpoint record", table)
		}
	}
	db, err := persistence.OpenSQL(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(ctx, db, 92); err == nil || !strings.Contains(err.Error(), "cannot discard offline checkpoint history") {
		t.Fatal("downgrade lost history", err)
	}
}

func TestOfflineCheckpointChecksIdentityAndPolicyTwice(t *testing.T) {
	f := newCheckpointFixture(t)
	ctx := t.Context()
	store := f.store(t, f.pool)
	token := []byte("owner")
	f.accounts["foreign"] = steeringPrincipal(t, identity.New("iso"))
	f.setPolicy(t, `permit(principal,action == DataGround::Action::"saveCheckpoint",resource);`)
	if err := store.Save(ctx, f.target, token, prepareCheckpoint); err != nil {
		t.Fatal(err)
	}
	unexpected := func(context.Context) ([32]byte, error) {
		t.Fatal("unauthorized caller reached workspace")
		return [32]byte{}, nil
	}
	for credential, want := range map[string]error{"foreign": authz.ErrDenied, "owner": authz.ErrDenied, "missing": authn.ErrInvalidCredential} {
		if _, err := store.Consume(ctx, f.target, []byte(credential), unexpected); !errors.Is(err, want) {
			t.Fatal("wrong entry refusal", err)
		}
	}
	f.setPolicy(t, `permit(principal,action,resource);`)
	wrong := f.target
	wrong.SessionID = identity.New("ses")
	if _, err := store.Consume(ctx, wrong, token, unexpected); !errors.Is(err, authz.ErrUnavailable) {
		t.Fatal("wildcard policy crossed sessions", err)
	}
	if plain, err := store.Consume(ctx, f.target, token, func(ctx context.Context) ([32]byte, error) {
		f.policy = nil
		return verifyCheckpoint(ctx)
	}); !errors.Is(err, authz.ErrUnavailable) || plain != nil {
		t.Fatal("withdrawn authority released continuation", err)
	}
	f.setPolicy(t, `permit(principal,action,resource) when { context.phase == "entry" };`)
	if plain, err := store.Consume(ctx, f.target, token, verifyCheckpoint); !errors.Is(err, authz.ErrDenied) || plain != nil {
		t.Fatal("entry authority bypassed effect check", err)
	}
	f.setPolicy(t, `permit(principal,action,resource);`)
	if plain, err := store.Consume(ctx, f.target, token, verifyCheckpoint); err != nil || string(plain) != privateCheckpoint {
		t.Fatal("denial consumed checkpoint", err)
	}
}

func TestOfflineCheckpointRejectsWrongKeyBindingAndAuditLoss(t *testing.T) {
	f := newCheckpointFixture(t)
	ctx := t.Context()
	token := []byte("owner")
	store := f.store(t, f.pool)
	if err := store.Save(ctx, f.target, token, prepareCheckpoint); err != nil {
		t.Fatal(err)
	}
	f.key[0] ^= 1
	if plain, err := f.store(t, f.pool).Consume(ctx, f.target, token, verifyCheckpoint); plain != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("wrong key accepted", err)
	}
	if plain, err := store.Consume(ctx, f.target, token, func(context.Context) ([32]byte, error) { return [32]byte{2}, nil }); plain != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("wrong binding accepted", err)
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE offline_checkpoint_decisions ADD CONSTRAINT fail_effect CHECK (phase<>'effect') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if plain, err := store.Consume(ctx, f.target, token, verifyCheckpoint); plain != nil || err == nil {
		t.Fatal("unaudited restore", err)
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE offline_checkpoint_decisions DROP CONSTRAINT fail_effect`); err != nil {
		t.Fatal(err)
	}
	if plain, err := store.Consume(ctx, f.target, token, verifyCheckpoint); err != nil || string(plain) != privateCheckpoint {
		t.Fatal("failed verification burned checkpoint", err)
	}
}

func TestOfflineCheckpointWorkspaceRequiresExplicitAuthority(t *testing.T) {
	f := newCheckpointFixture(t)
	ctx := t.Context()
	token := []byte("owner")
	store := f.store(t, f.pool)
	legacy := f.policy
	called := false
	content := bytes.Repeat([]byte("private-workspace-file"), 512)
	prepare := func(context.Context) ([32]byte, []byte, error) {
		called = true
		return [32]byte{1}, bytes.Clone(content), nil
	}
	if err := store.SaveWorkspaceCheckpoint(ctx, f.target, token, prepare); !errors.Is(err, authz.ErrUnavailable) || called {
		t.Fatal("metadata permit read workspace", err)
	}
	if err := store.Save(ctx, f.target, token, prepare); !errors.Is(err, authz.ErrInvalid) {
		t.Fatal("metadata storage limit changed", err)
	}
	policy, err := authz.NewWorkspaceCheckpointPolicy(f.target, "workspace", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	f.policy = policy
	for range 2 {
		if err := store.SaveWorkspaceCheckpoint(ctx, f.target, token, prepare); err != nil {
			t.Fatal(err)
		}
	}
	var envelope []byte
	if err := f.pool.QueryRow(ctx, `SELECT envelope FROM offline_checkpoints WHERE contract='dataground.offline-checkpoint/v2'`).Scan(&envelope); err != nil || len(envelope) != len(content)+28 || bytes.Contains(envelope, []byte("private-workspace-file")) {
		t.Fatal("invalid encrypted snapshot", err)
	}
	f.policy = legacy
	if plain, err := store.ConsumeWorkspaceCheckpoint(ctx, f.target, token, verifyCheckpoint); !errors.Is(err, authz.ErrUnavailable) || plain != nil {
		t.Fatal("legacy policy read snapshot", err)
	}
	if plain, err := store.Consume(ctx, f.target, token, verifyCheckpoint); !errors.Is(err, persistence.ErrCheckpointUnavailable) || plain != nil {
		t.Fatal("metadata decoder accepted snapshot", err)
	}
	f.policy = policy
	if plain, err := store.ConsumeWorkspaceCheckpoint(ctx, f.target, token, func(ctx context.Context) ([32]byte, error) {
		f.policy = legacy
		return verifyCheckpoint(ctx)
	}); !errors.Is(err, authz.ErrUnavailable) || plain != nil {
		t.Fatal("effect authorized after withdrawal", err)
	}
	f.policy = policy
	if plain, err := store.ConsumeWorkspaceCheckpoint(ctx, f.target, token, verifyCheckpoint); err != nil || !bytes.Equal(plain, content) {
		t.Fatal("snapshot unavailable", err)
	}
	if plain, err := store.ConsumeWorkspaceCheckpoint(ctx, f.target, token, verifyCheckpoint); !errors.Is(err, persistence.ErrCheckpointUnavailable) || plain != nil {
		t.Fatal("snapshot replay", err)
	}
	db, err := persistence.OpenSQL(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(ctx, db, 93); err == nil || !strings.Contains(err.Error(), "cannot discard offline checkpoint history") {
		t.Fatal("downgrade lost snapshot history", err)
	}
}

func TestOfflineCheckpointHistoryRequiresSeparatePolicy(t *testing.T) {
	ctx := t.Context()
	f := newCheckpointFixture(t)
	old, err := authz.NewWorkspaceCheckpointPolicy(f.target, "files", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	store := f.store(t, f.pool)
	history := store.WithNativeHistory()
	token := []byte("owner")
	for _, legacy := range []*authz.CheckpointPolicy{f.policy, old} {
		f.policy = legacy
		if err := history.SaveWorkspaceCheckpoint(ctx, f.target, token, func(context.Context) ([32]byte, []byte, error) {
			t.Fatal("old permit reached history")
			return [32]byte{}, nil, nil
		}); !errors.Is(err, authz.ErrUnavailable) {
			t.Fatal(err)
		}
	}
	f.policy, err = authz.NewHistoryCheckpointPolicy(f.target, "history", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	if err := history.SaveWorkspaceCheckpoint(ctx, f.target, token, prepareCheckpoint); err != nil {
		t.Fatal(err)
	}
	f.policy = old
	if data, err := store.ConsumeWorkspaceCheckpoint(ctx, f.target, token, verifyCheckpoint); data != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("workspace store released native history", err)
	}
	if data, err := history.ConsumeWorkspaceCheckpoint(ctx, f.target, token, verifyCheckpoint); data != nil || !errors.Is(err, authz.ErrUnavailable) {
		t.Fatal("legacy policy released native history", err)
	}
	db, err := persistence.OpenSQL(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(ctx, db, 95); err == nil || !strings.Contains(err.Error(), "cannot discard offline checkpoint history") {
		t.Fatal("downgrade lost history", err)
	}
}
