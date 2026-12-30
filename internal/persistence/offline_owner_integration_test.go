package persistence_test

import (
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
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

func signedFence(t *testing.T, target authz.CheckpointTarget, id string) ([32]byte, authz.OwnerFence, [64]byte) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	fence := authz.OwnerFence{Target: target, AttemptID: id, Binding: [32]byte{1}}
	msg, err := fence.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	return [32]byte(pub), fence, [64]byte(ed25519.Sign(key, msg))
}

func TestOfflineOwnerReplacementRequiresFenceAndCurrentAuthority(t *testing.T) {
	ctx := t.Context()
	f, store, id := stagedHistory(t)
	token := []byte("owner")
	policy, err := authz.NewOwnerRecoveryPolicy(f.target, "recovery", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	pin, fence, sig := signedFence(t, f.target, id)
	current := f.policy
	resolve := func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return current }
	recovery := store.WithOwnerRecovery(resolve, pin)
	reject := func(want error) {
		t.Helper()
		next, err := recovery.ReplaceWorkspaceStartup(ctx, f.target, token, verifyCheckpoint)
		if next != "" || !errors.Is(err, want) {
			t.Fatal("unsafe reissue", err)
		}
	}
	reject(authz.ErrUnavailable)
	current = policy
	reject(persistence.ErrCheckpointUnavailable)
	repo := persistence.NewRepository(f.pool)
	other, forged, otherSig := signedFence(t, f.target, id)
	if err := repo.RecordOfflineOwnerFence(ctx, f.target, pin, forged, otherSig); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("accepted foreign signer", err)
	}
	wrong, stale, staleSig := signedFence(t, f.target, identity.New("cor"))
	if err := repo.RecordOfflineOwnerFence(ctx, f.target, wrong, stale, staleSig); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("accepted unrelated launch", err)
	}
	if got, err := store.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); err != nil || got != id {
		t.Fatal("invalid observation retired live owner", err)
	}
	record := func() {
		t.Helper()
		if err := repo.RecordOfflineOwnerFence(ctx, f.target, pin, fence, sig); err != nil {
			t.Fatal(err)
		}
	}
	record()
	record()
	// Simulate old SQL writers which cannot see the new intermediate state.
	if _, err := f.pool.Exec(ctx, `INSERT INTO offline_checkpoint_attachments
        (isolation_domain_id,session_id,checkpoint_id,correlation_id)
        SELECT isolation_domain_id,session_id,checkpoint_id,correlation_id FROM offline_checkpoint_consumptions`); err == nil || !strings.Contains(err.Error(), "offline owner has been fenced") {
		t.Fatal("legacy claim bypassed fence", err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO offline_owner_replacements
        (isolation_domain_id,session_id,checkpoint_id,prior_attempt,correlation_id)
        SELECT isolation_domain_id,session_id,checkpoint_id,correlation_id,$1 FROM offline_checkpoint_consumptions`, identity.New("cor")); err == nil || !strings.Contains(err.Error(), "replacement_requires_witness") {
		t.Fatal("legacy replacement bypassed witness", err)
	}
	db, err := persistence.OpenSQL(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(ctx, db, 98); err == nil || !strings.Contains(err.Error(), "cannot discard offline checkpoint history") {
		t.Fatal("downgrade lost fence", err)
	}
	if err := repo.RecordOfflineOwnerFence(ctx, f.target, other, forged, otherSig); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("overwrote fence", err)
	}
	if got, err := store.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); got != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("fenced transport observable", err)
	}
	if data, err := store.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id); data != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("fenced process attached", err)
	}
	recovery = store.WithOwnerRecovery(resolve, other)
	reject(persistence.ErrCheckpointUnavailable)
	recovery = f.store(t, f.pool).WithNativeHistory().WithOwnerRecovery(resolve, pin)
	original := f.policy
	for _, withdraw := range []func(){func() { current = nil }, func() { f.policy = nil }} {
		next, err := recovery.ReplaceWorkspaceStartup(ctx, f.target, token, func(ctx context.Context) ([32]byte, error) {
			withdraw()
			return verifyCheckpoint(ctx)
		})
		if next != "" || !errors.Is(err, authz.ErrUnavailable) {
			t.Fatal("grant withdrawal ignored", err)
		}
		current, f.policy = policy, original
	}
	f.accounts["other"] = steeringPrincipal(t, f.target.IsolationDomainID)
	if got, err := recovery.ReplaceWorkspaceStartup(ctx, f.target, []byte("other"), verifyCheckpoint); got != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("different actor replaced owner", err)
	}
	if got, err := recovery.ReplaceWorkspaceStartup(ctx, f.target, token, func(context.Context) ([32]byte, error) { return [32]byte{2}, nil }); got != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("binding substitution", err)
	}
	next, err := recovery.ReplaceWorkspaceStartup(ctx, f.target, token, verifyCheckpoint)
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
	record()
	reject(persistence.ErrCheckpointUnavailable)
	for _, table := range []string{"offline_owner_replacements", "offline_owner_fences"} {
		if _, err := f.pool.Exec(ctx, "DELETE FROM "+table); err == nil {
			t.Fatal("mutable receipt", table)
		}
	}
}

func TestOfflineOwnerFenceRacesAttachment(t *testing.T) {
	ctx := t.Context()
	f, store, id := stagedHistory(t)
	pin, fence, sig := signedFence(t, f.target, id)
	repo := persistence.NewRepository(f.pool)
	start := make(chan struct{})
	recorded := make(chan error, 1)
	go func() { <-start; recorded <- repo.RecordOfflineOwnerFence(ctx, f.target, pin, fence, sig) }()
	close(start)
	data, claimErr := store.ClaimWorkspaceStartup(ctx, f.target, []byte("owner"), verifyCheckpoint, id)
	recordErr := <-recorded
	if claimErr == nil && string(data) == privateCheckpoint && errors.Is(recordErr, persistence.ErrCheckpointUnavailable) {
		return
	}
	if recordErr == nil && data == nil && errors.Is(claimErr, persistence.ErrCheckpointUnavailable) {
		return
	}
	t.Fatal("expected one fence or attachment", recordErr, claimErr)
}

func TestOfflineOwnerReplacementRaces(t *testing.T) {
	f, store, id := stagedHistory(t)
	ctx := t.Context()
	pin, fence, sig := signedFence(t, f.target, id)
	if err := persistence.NewRepository(f.pool).RecordOfflineOwnerFence(ctx, f.target, pin, fence, sig); err != nil {
		t.Fatal(err)
	}
	policy, err := authz.NewOwnerRecoveryPolicy(f.target, "recovery", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	recovery := store.WithOwnerRecovery(func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return policy }, pin)
	results := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			_, err := recovery.ReplaceWorkspaceStartup(ctx, f.target, []byte("owner"), verifyCheckpoint)
			results <- err
		}()
	}
	close(start)
	win, lose := <-results, <-results
	if win != nil {
		win, lose = lose, win
	}
	if win != nil || !errors.Is(lose, persistence.ErrCheckpointUnavailable) {
		t.Fatal("expected a single winning transition", win, lose)
	}
}
