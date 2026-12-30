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

func prepareHosted(ctx context.Context) ([32]byte, []byte, error) {
	data := binary.BigEndian.AppendUint32(nil, uint32(len(privateCheckpoint)))
	data = append(data, privateCheckpoint...)
	return [32]byte{1}, append(data, "synthetic archive"...), nil
}

func TestOfflineHostedCheckpointRecovery(t *testing.T) {
	ctx := t.Context()
	f := newCheckpointFixture(t)
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	route := authz.HostRoute{Source: identity.New("hst"), Destination: identity.New("hst"), WitnessKey: [32]byte(pub)}
	token := []byte("owner")
	hosted, err := authz.NewHostedCheckpointPolicy(f.target, "hosted", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	f.policy = hosted
	grant, err := authz.NewHostRecoveryPolicy(f.target, "transfer", []byte(`permit(principal,action==DataGround::Action::"recoverHostedCheckpoint",resource)
        when { context.hostID==context.destinationHostID && context.sourceHostID=="`+route.Source+`" && context.destinationHostID=="`+route.Destination+`" };`))
	if err != nil {
		t.Fatal(err)
	}
	current := grant
	resolve := func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return current }
	store := func(r authz.HostRoute, host string) *persistence.OfflineCheckpointStore {
		t.Helper()
		s, err := f.store(t, f.pool).WithHostRecovery(r, host, resolve)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	src, dst := store(route, route.Source), store(route, route.Destination)
	if _, err := src.WithHostRecovery(route, identity.New("hst"), resolve); !errors.Is(err, authz.ErrInvalid) {
		t.Fatal("unrelated host was accepted", err)
	}
	if err := dst.SaveWorkspaceCheckpoint(ctx, f.target, token, prepareHosted); !errors.Is(err, authz.ErrDenied) {
		t.Fatal("saved at the wrong host", err)
	}
	if err := src.SaveWorkspaceCheckpoint(ctx, f.target, token, prepareHosted); err != nil {
		t.Fatal(err)
	}
	if data, err := src.ConsumeWorkspaceCheckpoint(ctx, f.target, token, verifyCheckpoint); data != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("bypassed staged startup", err)
	}
	substituted := route
	substituted.Destination = identity.New("hst")
	for _, candidate := range []*persistence.OfflineCheckpointStore{store(substituted, route.Source), dst} {
		if data, id, err := candidate.BeginWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); data != nil || id != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
			t.Fatal("redirected original launch", err)
		}
	}
	archive, original, err := src.BeginWorkspaceStartup(ctx, f.target, token, verifyCheckpoint)
	if err != nil || original == "" || string(archive) != "synthetic archive" {
		t.Fatal("wrong original archive", err)
	}
	reject := func(want error) {
		t.Helper()
		if data, id, err := dst.RecoverHostStartup(ctx, f.target, token, verifyCheckpoint); data != nil || id != "" || !errors.Is(err, want) {
			t.Fatal("unsafe recovery", err)
		}
	}
	reject(persistence.ErrCheckpointUnavailable)
	if data, err := dst.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, original); data != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("destination claimed source transport", err)
	}
	f.fenceSource(t, src, original, route, key)
	current, err = authz.NewOwnerRecoveryPolicy(f.target, "old", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	reject(authz.ErrUnavailable)
	current = grant
	for _, withdraw := range []func(){func() { current = nil }, func() { f.policy = nil }} {
		data, id, err := dst.RecoverHostStartup(ctx, f.target, token, func(ctx context.Context) ([32]byte, error) {
			withdraw()
			return verifyCheckpoint(ctx)
		})
		if data != nil || id != "" || !errors.Is(err, authz.ErrUnavailable) {
			t.Fatal("released bytes after grant withdrawal", err)
		}
		current, f.policy = grant, hosted
	}
	f.accounts["other"] = steeringPrincipal(t, f.target.IsolationDomainID)
	if data, id, err := dst.RecoverHostStartup(ctx, f.target, []byte("other"), verifyCheckpoint); data != nil || id != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("actor changed", err)
	}
	next := f.raceHostRecovery(t, original, [2]*persistence.OfflineCheckpointStore{dst, store(route, route.Destination)})
	if data, err := src.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, next); data != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("source claimed destination launch", err)
	}
	current, err = authz.NewHostRecoveryPolicy(f.target, "limited", []byte(`permit(principal,action,resource) when {context.phase=="entry"};`))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := dst.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); got != "" || !errors.Is(err, authz.ErrDenied) {
		t.Fatal("observed with withdrawn grant", err)
	}
	if data, err := dst.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, next); data != nil || !errors.Is(err, authz.ErrDenied) {
		t.Fatal("claimed with withdrawn grant", err)
	}
	current = grant
	if got, err := dst.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); err != nil || got != next {
		t.Fatal("lost destination launch", err)
	}
	if data, err := dst.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, next); err != nil || string(data) != privateCheckpoint {
		t.Fatal("continuation unavailable", err)
	}
	reject(persistence.ErrCheckpointUnavailable)
	var receipts int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM offline_owner_replacements r JOIN offline_checkpoint_decisions d USING(isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
        WHERE d.source_host=$1 AND d.local_host=$2 AND d.destination_host=$2 AND d.action='recoverHostedCheckpoint' AND d.outcome='allowed'`, route.Source, route.Destination).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatal("missing host audit", err)
	}
	db, err := persistence.OpenSQL(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(ctx, db, 99); err == nil || !strings.Contains(err.Error(), "cannot discard offline checkpoint history") {
		t.Fatal("downgrade lost host history", err)
	}
}

func (f *checkpointFixture) fenceSource(t *testing.T, src *persistence.OfflineCheckpointStore, original string, route authz.HostRoute, key ed25519.PrivateKey) {
	t.Helper()
	ctx := t.Context()
	token := []byte("owner")
	substituted := route
	substituted.Destination = identity.New("hst")
	fence := authz.OwnerFence{Target: f.target, AttemptID: original, Binding: [32]byte{1}}
	sign := func(stmt authz.OwnerFence, r authz.HostRoute) [64]byte {
		t.Helper()
		msg, err := stmt.HostSigningBytes(r)
		if err != nil {
			t.Fatal(err)
		}
		return [64]byte(ed25519.Sign(key, msg))
	}
	repo := persistence.NewRepository(f.pool)
	legacy, err := fence.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	oldSig := [64]byte(ed25519.Sign(key, legacy))
	if err := repo.RecordOfflineOwnerFence(ctx, f.target, route.WitnessKey, fence, oldSig); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("accepted v1 witness", err)
	}
	if err := repo.RecordHostFence(ctx, f.target, route, fence, oldSig); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("accepted v1 signature", err)
	}
	if err := repo.RecordHostFence(ctx, f.target, substituted, fence, sign(fence, substituted)); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("pinned route changed", err)
	}
	changed := fence
	changed.Binding[0]++
	if err := repo.RecordHostFence(ctx, f.target, route, changed, sign(changed, route)); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("pinned binding changed", err)
	}
	if got, err := src.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); err != nil || got != original {
		t.Fatal("invalid fence retired source", err)
	}
	sig := sign(fence, route)
	for range 2 {
		if err := repo.RecordHostFence(ctx, f.target, route, fence, sig); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := src.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, original); data != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("fenced source attached", err)
	}
}

func (f *checkpointFixture) raceHostRecovery(t *testing.T, original string, stores [2]*persistence.OfflineCheckpointStore) string {
	t.Helper()
	ctx := t.Context()
	type result struct {
		data []byte
		id   string
		err  error
	}
	ready := make(chan struct{})
	results := make(chan result, 2)
	for _, candidate := range stores {
		go func() {
			<-ready
			data, id, err := candidate.RecoverHostStartup(ctx, f.target, []byte("owner"), verifyCheckpoint)
			results <- result{data, id, err}
		}()
	}
	close(ready)
	win, lose := <-results, <-results
	if win.err != nil {
		win, lose = lose, win
	}
	if win.err != nil || win.id == original || win.id == "" || string(win.data) != "synthetic archive" || lose.data != nil || lose.id != "" || !errors.Is(lose.err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("expected one installation archive", win.err, lose.err)
	}
	return win.id
}
