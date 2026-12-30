package persistence_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func (f *checkpointFixture) exerciseRelocation(t *testing.T, inv *runtimeQuestionFixture, original authz.HostRoute, key ed25519.PrivateKey, launch string, attached *persistence.OfflineCheckpointStore, replace func() *persistence.OfflineCheckpointStore, committed bool) {
	t.Helper()
	ctx := t.Context()
	token := []byte("owner")
	target, permit, _ := f.reserveTransfer(t, launch, attached)
	next := authz.HostRoute{Source: original.Destination, Destination: identity.New("hst"), WitnessKey: original.WitnessKey}
	fence := authz.OwnerFence{Target: f.target, AttemptID: launch, Binding: [32]byte{1}}
	record := func(stop authz.OwnerFence, destination string, want error) {
		t.Helper()
		msg, err := stop.FollowupSigningBytes(target, original, destination)
		if err != nil {
			t.Fatal(err)
		}
		sig := [64]byte(ed25519.Sign(key, msg))
		if err := inv.repository.RecordFollowupFence(ctx, target, original, destination, stop, sig); !errors.Is(err, want) {
			t.Fatal("unexpected fence import", err)
		}
	}
	grant, err := authz.NewHostRecoveryPolicy(f.target, "recover", []byte("permit(principal,action,resource);"))
	if err != nil {
		t.Fatal(err)
	}
	policy, err := authz.NewRelocatedFollowupPolicy(target, next, "move", []byte(`permit(principal,action==DataGround::Action::"reconcileRelocatedTurn",resource);`))
	if err != nil {
		t.Fatal(err)
	}
	current := policy
	check := func(s *persistence.OfflineCheckpointStore, route authz.HostRoute, want string, failure error) {
		t.Helper()
		bound, err := s.WithHostRecovery(route, route.Destination, func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return grant })
		if err != nil {
			t.Fatal(err)
		}
		bound, err = bound.WithFollowupReconciliationPolicy(func(context.Context, authz.CheckpointTarget, string) *authz.FollowupPolicy { return current })
		if err != nil {
			t.Fatal(err)
		}
		got, err := bound.ReconcileRelocatedFollowup(ctx, target, token, fence.Binding)
		if !errors.Is(err, failure) || got != want {
			t.Fatal("unexpected relocated result", got, err)
		}
	}
	wrong := fence
	wrong.AttemptID = identity.New("cor")
	record(wrong, next.Destination, persistence.ErrCheckpointUnavailable)
	evidence := dgruntime.FollowupObservation{LaunchID: launch, Binding: fence.Binding, EvidenceDigest: [32]byte{2}, Status: "failed"}
	observe := func() error { return inv.repository.RecordFollowupObservation(ctx, target, original, evidence) }
	prior := attached
	if committed {
		if err := observe(); err != nil {
			t.Fatal(err)
		}
	} else {
		// This lease is newer than the attached worker's and has no recovery
		// receipt yet. The fence must still exclude it.
		prior = replace()
	}
	check(prior, next, "", persistence.ErrCheckpointUnavailable)
	record(fence, next.Destination, nil)
	record(fence, identity.New("hst"), persistence.ErrCheckpointUnavailable)
	check(prior, next, "", persistence.ErrCheckpointUnavailable)
	if committed {
		if err := permit.Check(ctx); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
			t.Fatal("fenced permit active", err)
		}
		if err := observe(); err != nil {
			t.Fatal("lost observation acknowledgement", err)
		}
	} else if err := observe(); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("accepted new evidence after fencing", err)
	}
	if err := permit.Record(ctx, "failed"); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("fenced worker wrote outcome", err)
	}
	replacement := replace()
	stale := recordedStore(t, replacement, target)
	if got, err := stale.ReconcileRecordedFollowup(ctx, target, token, fence.Binding); got != "" || !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("old host read", got, err)
	}
	other := next
	other.Destination = identity.New("hst")
	current, err = authz.NewRelocatedFollowupPolicy(target, other, "other", []byte("permit(principal,action,resource);"))
	if err != nil {
		t.Fatal(err)
	}
	check(replacement, other, "", persistence.ErrCheckpointUnavailable)
	current, err = authz.NewRelocatedFollowupPolicy(target, next, "entry", []byte(`permit(principal,action,resource) when {context.phase=="entry"};`))
	if err != nil {
		t.Fatal(err)
	}
	check(replacement, next, "", authz.ErrDenied)
	current = policy
	want := "pending"
	if committed {
		want = "failed"
	}
	check(replacement, next, want, nil)
	record(fence, next.Destination, nil)
	check(replacement, next, want, nil)
	newer := replace()
	check(replacement, next, "", persistence.ErrLeaseLost)
	check(newer, next, want, nil)
	if _, err := inv.pool.Exec(ctx, "DELETE FROM offline_followup_fences"); err == nil {
		t.Fatal("mutable host fence")
	}
	db, err := persistence.OpenSQL(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(ctx, db, 105); err == nil || !strings.Contains(err.Error(), "cannot discard followup host loss history") {
		t.Fatal("discarded host fence", err)
	}
}

func recordedStore(t *testing.T, s *persistence.OfflineCheckpointStore, target authz.FollowupTarget) *persistence.OfflineCheckpointStore {
	t.Helper()
	policy, err := authz.NewRecordedFollowupPolicy(target, "recorded", []byte("permit(principal,action,resource);"))
	if err != nil {
		t.Fatal(err)
	}
	bound, err := s.WithFollowupReconciliationPolicy(func(context.Context, authz.CheckpointTarget, string) *authz.FollowupPolicy { return policy })
	if err != nil {
		t.Fatal(err)
	}
	return bound
}
