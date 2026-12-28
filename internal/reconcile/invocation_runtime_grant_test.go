package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

type grantTestTurn struct {
	runtimeTurnStub
	closed bool
}

func (turn *grantTestTurn) Wait(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}
func (turn *grantTestTurn) Close() error {
	turn.closed = true
	return nil
}

type grantTestAdapter struct {
	runtimeAdapterStub
	closed bool
}

func (a *grantTestAdapter) Close() error {
	a.closed = true
	return nil
}

func TestRuntimeGrantLossStopsOnlyNativeWork(t *testing.T) {
	for _, tc := range []struct {
		name   string
		denyAt int
		want   error
	}{
		{"expired before reservation", 1, ErrEffectDenied},
		{"revoked during startup", 2, ErrAmbiguousEffect},
		{"revoked during turn", 3, ErrAmbiguousEffect},
		{"stalled during renewal", 3, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claim, effect, target := runtimeDriverFixture()
			store := &runtimeStoreStub{sourcePrepared: true, target: target, attemptErr: persistence.ErrInvocationRuntimeAttemptMissing}
			provider := &runtimeProviderStub{observation: execution.Observation{IsolationDomainID: target.IsolationDomainID, ExecutionID: "exe_runtime", State: "ready"}}
			turn := &grantTestTurn{}
			adapter := &grantTestAdapter{runtimeAdapterStub: runtimeAdapterStub{turn: turn}}
			calls := 0
			check := func(ctx context.Context, got persistence.InvocationRuntimeTarget) error {
				calls++
				if !invocationRuntimeTargetMatchesClaim(got, claim) || got.RevisionID != target.RevisionID {
					t.Fatal("unbound grant request")
				}
				if calls < tc.denyAt {
					return nil
				}
				if tc.want == context.DeadlineExceeded {
					<-ctx.Done()
					return nil // Even a late positive response cannot renew authority.
				}
				return execution.ErrProviderCredentialUseDenied
			}
			requests := InvocationRuntimeRequestBuilderFunc(func(target persistence.InvocationRuntimeTarget) (dgruntime.StartRequest, error) {
				return dgruntime.StartRequest{
					Prompt: "fixture", OutputSchema: target.OutputSchema,
					ApprovalMode: dgruntime.ApprovalLocked, SandboxMode: dgruntime.SandboxReadOnly,
				}, nil
			})
			executions := &runtimeExecutionSourceStub{value: execution.Execution{
				IsolationDomainID: target.IsolationDomainID, ID: "exe_runtime", State: "ready",
			}}
			driver, err := NewInvocationRuntimeDriver(
				store, &runtimeAuthorizerStub{}, requests, executions, provider,
				&runtimeAdapterFactoryStub{adapter: adapter}, &runtimeArtifactFinalizerStub{},
				InvocationRuntimeDriverConfig{
					LeaseDuration: time.Minute, RenewInterval: 50 * time.Millisecond, AuthorizeInference: check,
				},
			)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			result, err := driver.ApplyClaimed(ctx, claim, effect)
			if result != nil || !errors.Is(err, tc.want) || calls != tc.denyAt || ctx.Err() != nil || store.completeCalls != 0 || store.renewCalls != 1 {
				t.Fatalf("unexpected grant result: %v, checks %d, renewals %d", err, calls, store.renewCalls)
			}
			if tc.denyAt == 1 {
				if store.beginCalls != 0 || provider.startCalls != 0 {
					t.Fatal("denied grant reached startup")
				}
				return
			}
			if !adapter.closed || store.beginCalls != 1 || provider.startCalls != 1 {
				t.Fatal("lost adapter ownership or reservation")
			}
			if tc.denyAt == 2 {
				if adapter.startCalls != 0 {
					t.Fatal("revoked grant reached turn")
				}
				return
			}
			if !errors.Is(err, ErrAmbiguousEffect) || adapter.startCalls != 1 || turn.interrupts != 1 || !turn.closed {
				t.Fatal("active turn was not interrupted and released")
			}
		})
	}
}
