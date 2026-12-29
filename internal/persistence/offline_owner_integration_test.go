package persistence_test

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/persistence"
)

func stagedHistory(t *testing.T) (*checkpointFixture, *persistence.OfflineCheckpointStore, string) {
	t.Helper()
	f := newCheckpointFixture(t)
	policy, err := authz.NewHistoryCheckpointPolicy(f.target, "history", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	f.policy = policy
	store := f.store(t, f.pool).WithNativeHistory()
	ctx := t.Context()
	if err := store.SaveWorkspaceCheckpoint(ctx, f.target, []byte("owner"), func(context.Context) ([32]byte, []byte, error) {
		data := binary.BigEndian.AppendUint32(nil, uint32(len(privateCheckpoint)))
		data = append(data, privateCheckpoint...)
		return [32]byte{1}, append(data, 1), nil
	}); err != nil {
		t.Fatal(err)
	}
	_, id, err := store.BeginWorkspaceStartup(ctx, f.target, []byte("owner"), verifyCheckpoint)
	if err != nil {
		t.Fatal(err)
	}
	return f, store, id
}

func TestOfflineOwnerReplacementRequiresFenceAndCurrentAuthority(t *testing.T) {
	ctx := t.Context()
	f, store, id := stagedHistory(t)
	token := []byte("owner")
	policy, err := authz.NewOwnerRecoveryPolicy(f.target, "recovery", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	current := f.policy
	stopped, withdraw := false, false
	calls := 0
	recovery := store.WithOwnerRecovery(func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return current },
		func(_ context.Context, target authz.CheckpointTarget, attempt string, binding [32]byte) bool {
			calls++
			if withdraw {
				current = nil
			}
			return stopped && target == f.target && attempt == id && binding == ([32]byte{1})
		})
	reject := func(want error) {
		t.Helper()
		next, err := recovery.ReplaceWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id)
		if next != "" || !errors.Is(err, want) {
			t.Fatal("unsafe reissue", err)
		}
	}
	reject(authz.ErrUnavailable)
	if calls != 0 {
		t.Fatal("history policy reached recovery observer")
	}
	current = policy
	reject(persistence.ErrCheckpointUnavailable)
	stopped, withdraw = true, true
	reject(authz.ErrUnavailable)
	current, withdraw = policy, false
	original := f.policy
	f.policy = nil
	reject(authz.ErrUnavailable)
	f.policy = original
	next, err := recovery.ReplaceWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id)
	if err != nil || next == "" || next == id {
		t.Fatal("missing replacement", err)
	}
	reject(persistence.ErrCheckpointUnavailable)
	if got, err := store.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); err != nil || got != next {
		t.Fatal("lost replacement receipt", err)
	}
	if data, err := store.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id); data != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("superseded process attached", err)
	}
	if data, err := store.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, next); string(data) != privateCheckpoint || err != nil {
		t.Fatal("new owner could not attach", err)
	}
	reject(persistence.ErrCheckpointUnavailable)
	if _, err := f.pool.Exec(ctx, "DELETE FROM offline_owner_replacements"); err == nil {
		t.Fatal("mutable replacement")
	}
}

func TestOfflineOwnerReplacementRacesAttachment(t *testing.T) {
	f, store, id := stagedHistory(t)
	ctx := t.Context()
	token := []byte("owner")
	policy, err := authz.NewOwnerRecoveryPolicy(f.target, "recovery", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	recovery := store.WithOwnerRecovery(func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return policy },
		func(context.Context, authz.CheckpointTarget, string, [32]byte) bool { return true })
	results := make(chan error, 3)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			_, err := recovery.ReplaceWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id)
			results <- err
		}()
	}
	go func() {
		<-start
		_, err := store.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id)
		results <- err
	}()
	close(start)
	successes := 0
	for range 3 {
		if err := <-results; err == nil {
			successes++
		} else if !errors.Is(err, persistence.ErrCheckpointUnavailable) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatal("expected a single winning transition", successes)
	}
}
