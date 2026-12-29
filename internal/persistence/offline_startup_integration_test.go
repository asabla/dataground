package persistence_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/persistence"
)

func TestOfflineCheckpointStartupAcrossSupervisors(t *testing.T) {
	ctx := t.Context()
	f := newCheckpointFixture(t)
	policy, err := authz.NewWorkspaceCheckpointPolicy(f.target, "startup", []byte(`permit(principal,action,resource);`))
	if err != nil {
		t.Fatal(err)
	}
	f.policy = policy
	token := []byte("owner")
	f.accounts["peer"] = steeringPrincipal(t, f.target.IsolationDomainID)
	store := f.store(t, f.pool)
	archive := bytes.Repeat([]byte("private-archive"), 1024)
	if err := store.SaveWorkspaceCheckpoint(ctx, f.target, token, func(context.Context) ([32]byte, []byte, error) {
		frame := binary.BigEndian.AppendUint32(nil, uint32(len(privateCheckpoint)))
		frame = append(frame, privateCheckpoint...)
		return [32]byte{1}, append(frame, archive...), nil
	}); err != nil {
		t.Fatal(err)
	}
	if id, err := store.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); id != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("unlaunched checkpoint observable", err)
	}
	files, id, err := store.BeginWorkspaceStartup(ctx, f.target, token, verifyCheckpoint)
	if err != nil || id == "" || !bytes.Equal(files, archive) {
		t.Fatal("launch did not release just the archive", err)
	}
	other, err := persistence.OpenPool(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	replacement := f.store(t, other)
	if files, id, err := replacement.BeginWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); files != nil || id != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("repeated launch", err)
	}
	if frame, err := replacement.ConsumeWorkspaceCheckpoint(ctx, f.target, token, verifyCheckpoint); frame != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("bypassed attachment through ordinary restore", err)
	}
	if got, err := replacement.PendingWorkspaceStartup(ctx, f.target, []byte("peer"), verifyCheckpoint); got != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("different actor observed launch", err)
	}
	if got, err := replacement.PendingWorkspaceStartup(ctx, f.target, token, func(context.Context) ([32]byte, error) { return [32]byte{2}, nil }); got != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("different scope observed launch", err)
	}
	if got, err := replacement.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); err != nil || got != id {
		t.Fatal("lost original launch", err)
	}
	if data, err := replacement.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id+"changed"); data != nil || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("wrong launch attached", err)
	}
	if data, err := replacement.ClaimWorkspaceStartup(ctx, f.target, token, func(ctx context.Context) ([32]byte, error) {
		f.policy = nil
		return verifyCheckpoint(ctx)
	}, id); data != nil || !errors.Is(err, authz.ErrUnavailable) {
		t.Fatal("withdrawn authority attached", err)
	}
	f.policy = policy
	if _, err := f.pool.Exec(ctx, `ALTER TABLE offline_checkpoint_attachments ADD CONSTRAINT fail_attach CHECK (false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if data, err := replacement.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id); data != nil || err == nil {
		t.Fatal("missing receipt released continuation", err)
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE offline_checkpoint_attachments DROP CONSTRAINT fail_attach`); err != nil {
		t.Fatal(err)
	}
	type result struct {
		data []byte
		err  error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for _, candidate := range []*persistence.OfflineCheckpointStore{store, replacement} {
		go func() {
			<-start
			data, err := candidate.ClaimWorkspaceStartup(ctx, f.target, token, verifyCheckpoint, id)
			results <- result{data, err}
		}()
	}
	close(start)
	win, lose := <-results, <-results
	if win.err != nil {
		win, lose = lose, win
	}
	if win.err != nil || string(win.data) != privateCheckpoint || lose.data != nil || !errors.Is(lose.err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("expected one attachment", win.err, lose.err)
	}
	if got, err := store.PendingWorkspaceStartup(ctx, f.target, token, verifyCheckpoint); got != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("spent attachment still pending", err)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM offline_checkpoint_attachments`); err == nil {
		t.Fatal("mutable attachment")
	}
	db, err := persistence.OpenSQL(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(ctx, db, 94); err == nil || !strings.Contains(err.Error(), "cannot discard offline checkpoint history") {
		t.Fatal("downgrade lost pending or claimed launches", err)
	}
}
