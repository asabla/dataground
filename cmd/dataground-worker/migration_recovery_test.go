package main

import (
	"context"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/persistence"
	"github.com/asabla/dataground/internal/reconcile"
)

// A lost acknowledgement leaves exactly one external receipt. The replacement
// must revalidate its own deployment before observing even a completed effect.
func TestOwnedWorkerMigrationDuringClaimRecovery(t *testing.T) {
	config, _, _ := ownedWorkspaceFixture(t)
	for _, tc := range []struct{ command, state, phase, next string }{
		{"invoke", "running", "run-invocation", "observing"},
		{"cancel", "cancelling", "cancel-invocation", "cancelled"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			target := config.runtimeTarget()
			store := &migrationClaimStore{claim: persistence.OperationClaim{
				Kind: persistence.OperationKindInvocation, IsolationDomainID: target.isolationDomainID,
				ID: "op_0123456789abcdefghij", ResourceID: "inv_0123456789abcdefghij",
				Command: tc.command, ObservedState: tc.state, StateMachineVersion: 2, DeadlineAt: time.Now().Add(time.Hour),
			}}
			external := &migrationEffect{}
			route := reconcile.EffectRoute{OperationKind: store.claim.Kind, Phase: tc.phase}
			routes, err := reconcile.NewClaimedRoutedDriver(external, nil, map[reconcile.EffectRoute]reconcile.ClaimedEffectDriver{route: external})
			if err != nil {
				t.Fatal(err)
			}
			run := func(id string, receipt map[string]any) *migrationWorker {
				t.Helper()
				worker := newMigrationWorker(t, config, receipt)
				driver := &certificationBoundDriver{delegate: routes, readiness: worker.resources.readiness, target: target}
				ran, err := reconcile.New(store, driver, id).RunOne(t.Context(), store.claim.Kind)
				if !ran || err != nil {
					t.Fatal("failed to reconcile claim", err)
				}
				if err := worker.resources.Close(); err != nil {
					t.Fatal(err)
				}
				return worker
			}
			approved := ownedAcceptanceReceipt(*config.localAcceptance)
			first := run("original", approved)
			if store.effect.Status != "unknown" || store.claim.ObservedState != tc.state || external.applied != 1 || external.observed != 1 || first.deployment.checks.Load() != 2 {
				t.Fatal("unconfirmed effect was not retained")
			}
			for _, change := range []string{"standalone", "expired"} {
				invalid := ownedAcceptanceReceipt(*config.localAcceptance)
				if change == "standalone" {
					invalid["profile"] = standalone0114Profile
					invalid["openShellVersion"] = "0.1.14"
					invalid["governedWorkerEligible"] = false
				} else {
					invalid["expiresAt"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
				}
				blocked := run(change, invalid)
				if blocked.deployment.checks.Load() != 0 || store.effect.Status != "unknown" || store.claim.ObservedState != tc.state || external.applied != 1 || external.observed != 1 {
					t.Fatalf("%s evidence reached recovery", change)
				}
			}
			replacement := run("rollback", approved)
			if replacement.deployment.checks.Load() != 1 || replacement.deployment.closes.Load() != 1 ||
				external.applied != 1 || external.observed != 2 || external.observer != "rollback" ||
				store.effect.Status != "succeeded" || store.effect.Observation["phase"] != tc.phase ||
				store.claim.ObservedState != tc.next || store.retries != 3 {
				t.Fatal("replacement failed to observe exactly once without repeating the effect")
			}
		})
	}
}

// Only the command's current claim and its one durable effect survive a restart.
type migrationClaimStore struct {
	claim   persistence.OperationClaim
	effect  persistence.EffectRecord
	retries int
}

func (s *migrationClaimStore) ClaimNext(_ context.Context, _, worker string, _ time.Duration) (*persistence.OperationClaim, error) {
	s.claim.FencingToken++
	s.claim.LeaseOwner = worker
	claim := s.claim
	return &claim, nil
}

func (s *migrationClaimStore) PrepareEffect(_ context.Context, claim persistence.OperationClaim, phase string, digest [32]byte) (persistence.EffectRecord, error) {
	if s.effect.EffectID == "" {
		s.effect = persistence.EffectRecord{OperationID: claim.ID, OperationKind: claim.Kind, IsolationDomainID: claim.IsolationDomainID, EffectID: "fixture", Phase: phase, RequestDigest: digest, Status: "prepared"}
	}
	if s.effect.RequestDigest != digest {
		return persistence.EffectRecord{}, reconcile.ErrEffectInvalid
	}
	return s.effect, nil
}

func (s *migrationClaimStore) RecordEffect(_ context.Context, _ persistence.EffectRecord, status string, result map[string]any, _ string) error {
	s.effect.Status, s.effect.Observation = status, result
	return nil
}

func (s *migrationClaimStore) Advance(_ context.Context, _ persistence.OperationClaim, state string, _ map[string]any) error {
	s.claim.ObservedState = state
	return nil
}

func (s *migrationClaimStore) ScheduleRetry(context.Context, persistence.OperationClaim, string, string, time.Time) error {
	s.retries++
	return nil
}

func (*migrationClaimStore) Fail(context.Context, persistence.OperationClaim, persistence.OperationFailureReason) error {
	return reconcile.ErrEffectInvalid
}

type migrationEffect struct {
	applied, observed int
	observer          string
	receipt           map[string]any
}

func (*migrationEffect) Observe(context.Context, persistence.EffectRecord) (map[string]any, bool, error) {
	return nil, false, reconcile.ErrEffectClaimRequired
}

func (*migrationEffect) Apply(context.Context, persistence.EffectRecord) (map[string]any, error) {
	return nil, reconcile.ErrEffectClaimRequired
}

func (e *migrationEffect) ObserveClaimed(_ context.Context, claim persistence.OperationClaim, _ persistence.EffectRecord) (map[string]any, bool, error) {
	e.observed++
	e.observer = claim.LeaseOwner
	return e.receipt, e.receipt != nil, nil
}

func (e *migrationEffect) ApplyClaimed(_ context.Context, _ persistence.OperationClaim, effect persistence.EffectRecord) (map[string]any, error) {
	e.applied++
	e.receipt = map[string]any{"phase": effect.Phase}
	return nil, reconcile.ErrAmbiguousEffect
}
