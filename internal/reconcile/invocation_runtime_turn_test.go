package reconcile

import (
	"context"
	"errors"
	"testing"

	"github.com/asabla/dataground/internal/execution"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func TestRuntimeWaitClassifiesObservedOutcomes(t *testing.T) {
	for _, test := range []struct {
		name        string
		waitErr     error
		interrupted bool
		wantErr     error
		wantCode    string
	}{
		{name: "completed"},
		{name: "cancelled event with successful wait", interrupted: true, wantErr: dgruntime.ErrTurnInterrupted, wantCode: "RUNTIME_TURN_INTERRUPTED"},
		{name: "failed", waitErr: dgruntime.ErrTurnFailed, wantErr: dgruntime.ErrTurnFailed, wantCode: "RUNTIME_TURN_FAILED"},
		{name: "deadline without terminal receipt", waitErr: context.DeadlineExceeded, wantErr: context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			outcome := classifyRuntimeWait(test.waitErr, test.interrupted)
			if !errors.Is(outcome.err, test.wantErr) || outcome.failureCode != test.wantCode {
				t.Fatalf("outcome = %+v, want %v/%q", outcome, test.wantErr, test.wantCode)
			}
		})
	}
}

func TestRuntimeExecutionReadinessBindsTheExactObservation(t *testing.T) {
	ref := execution.ExecutionRef{IsolationDomainID: "iso_fixture", ID: "exe_fixture"}
	for _, test := range []struct {
		state, executionID string
		want               error
	}{
		{state: "ready", executionID: ref.ID},
		{state: "starting", executionID: ref.ID, want: ErrInvocationRuntimeExecutionNotReady},
		{state: "terminated", executionID: ref.ID, want: ErrEffectTerminal},
		{state: "ready", executionID: "exe_other", want: ErrAmbiguousEffect},
		{state: "", executionID: ref.ID, want: ErrAmbiguousEffect},
	} {
		observation := execution.Observation{IsolationDomainID: ref.IsolationDomainID, ExecutionID: test.executionID, State: test.state}
		if err := invocationExecutionReadiness(ref, observation); !errors.Is(err, test.want) {
			t.Errorf("observation %q/%q returned %v, want %v", test.state, test.executionID, err, test.want)
		}
	}
}
