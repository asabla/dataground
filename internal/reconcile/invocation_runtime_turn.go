package reconcile

import (
	"context"
	"errors"

	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func invocationExecutionReadiness(ref execution.ExecutionRef, observation execution.Observation) error {
	if observation.IsolationDomainID != ref.IsolationDomainID ||
		observation.ExecutionID != ref.ID || observation.State == "" {
		return errors.Join(ErrAmbiguousEffect, ErrInvocationRuntimeTargetMismatch)
	}
	switch observation.State {
	case "ready":
		return nil
	case "terminated":
		return errors.Join(ErrEffectTerminal, ErrInvocationRuntimeExecutionTerminated)
	default:
		return ErrInvocationRuntimeExecutionNotReady
	}
}

type invocationTurnRequest struct {
	target         persistence.InvocationRuntimeTarget
	ref            execution.ExecutionRef
	request        dgruntime.StartRequest
	output         *invocationRuntimeOutput
	sourcePrepared bool
}

// This stage owns the native session and adapter until the turn is drained.
func (driver *InvocationRuntimeDriver) runClaimedSession(
	runCtx context.Context,
	claim persistence.OperationClaim,
	effect persistence.EffectRecord,
	prepared invocationTurnRequest,
) (result map[string]any, runErr error) {
	session, completeWorkspace, err := driver.startRuntimeSession(runCtx, claim, effect, prepared.target, prepared.ref, prepared.request)
	if err != nil {
		return nil, err
	}
	if driver.workspaceCompletion != nil {
		defer func() {
			if err := session.Close(); err != nil {
				result = nil
				runErr = errors.Join(runErr, ErrAmbiguousEffect, err)
			}
		}()
		// Owner setup and intent persistence can outlive the prior claim check.
		// Keep the original connection for cleanup if cancellation won that race.
		claim, err = driver.store.RenewLease(runCtx, claim, driver.leaseDuration)
		if err != nil {
			return nil, errors.Join(ErrAmbiguousEffect, err)
		}
		if err := driver.authorizer.AuthorizeInvocationRuntime(runCtx, prepared.target, prepared.request); err != nil {
			return nil, errors.Join(ErrAmbiguousEffect, err)
		}
		if err := driver.ready(runCtx); err != nil {
			return nil, errors.Join(ErrAmbiguousEffect, err)
		}
	}
	adapter, err := driver.adapters.New(session)
	if err != nil {
		_ = session.Close()
		return nil, err
	}
	defer adapter.Close()
	if !prepared.sourcePrepared {
		if _, err := driver.store.BeginInvocationRuntimeAttempt(runCtx, claim, effect); err != nil {
			return nil, err
		}
	}
	// A grant can lapse during session setup or reservation. Keep cleanup
	// ownership and the existing no-replay rule for a reserved attempt.
	if err := driver.checkInference(runCtx, prepared.target); err != nil {
		return nil, errors.Join(ErrAmbiguousEffect, err)
	}
	turn, err := adapter.Start(runCtx, prepared.request)
	if err != nil {
		return nil, errors.Join(ErrAmbiguousEffect, err)
	}
	defer turn.Close()
	return driver.runTurn(
		runCtx,
		claim,
		effect,
		turn,
		prepared.output,
		prepared.target,
		prepared.ref,
		prepared.request.Artifacts,
		prepared.request.QuestionMode == dgruntime.QuestionInteractive,
		prepared.request.QuestionTimeout,
		completeWorkspace,
	)
}

type runtimeWaitOutcome struct {
	err         error
	failureCode string
}

func classifyRuntimeWait(err error, interrupted bool) runtimeWaitOutcome {
	// A retained cancellation event rules out success when an adapter returns nil.
	if err == nil && interrupted {
		err = dgruntime.ErrTurnInterrupted
	}
	outcome := runtimeWaitOutcome{err: err}
	switch {
	case errors.Is(err, dgruntime.ErrTurnInterrupted):
		outcome.failureCode = "RUNTIME_TURN_INTERRUPTED"
	case errors.Is(err, dgruntime.ErrTurnFailed):
		outcome.failureCode = "RUNTIME_TURN_FAILED"
	}
	return outcome
}

type runtimeTurnCompletion struct {
	output          *invocationRuntimeOutput
	target          persistence.InvocationRuntimeTarget
	ref             execution.ExecutionRef
	declarations    []dgruntime.ArtifactDeclaration
	finishWorkspace invocationWorkspaceFinish
}

func (driver *InvocationRuntimeDriver) completeRuntimeTurn(
	ctx context.Context,
	claim *persistence.OperationClaim,
	effect persistence.EffectRecord,
	outcome runtimeWaitOutcome,
	completion runtimeTurnCompletion,
) (map[string]any, error) {
	if outcome.err != nil {
		if outcome.failureCode == "" {
			return nil, errors.Join(ErrAmbiguousEffect, outcome.err)
		}
		return nil, driver.recordTerminalRuntimeFailure(ctx, *claim, effect, outcome.failureCode, outcome.err, completion.finishWorkspace)
	}
	result, resultErr := completion.output.Result()
	if resultErr != nil {
		if completion.output.messageSequence == 0 {
			return nil, driver.recordTerminalRuntimeFailure(ctx, *claim, effect, "RUNTIME_OUTPUT_INVALID", resultErr, completion.finishWorkspace)
		}
		err := driver.retainInvalidRuntimeOutput(ctx, *claim, effect, completion.output.messageSequence)
		if errors.Is(err, ErrEffectTerminal) && completion.finishWorkspace != nil {
			if finishErr := completion.finishWorkspace(ctx, *claim); finishErr != nil {
				return nil, errors.Join(ErrAmbiguousEffect, finishErr)
			}
		}
		return nil, err
	}
	renewed, err := driver.publishInvocationArtifacts(ctx, *claim, effect, completion.target, completion.ref, completion.declarations)
	if err != nil {
		return nil, errors.Join(ErrAmbiguousEffect, err)
	}
	// Deferred interaction cleanup must see the latest lease after artifact writes.
	*claim = renewed
	if err := driver.ready(ctx); err != nil {
		return nil, errors.Join(ErrAmbiguousEffect, err)
	}
	if _, err := driver.store.CompleteInvocationRuntimeAttempt(ctx, *claim, effect, result); err != nil {
		return nil, errors.Join(ErrAmbiguousEffect, err)
	}
	if completion.finishWorkspace != nil {
		// Record the native outcome before cleanup so replacement workers can
		// recover the workspace from the recorded attempt.
		if err := completion.finishWorkspace(ctx, *claim); err != nil {
			return nil, errors.Join(ErrAmbiguousEffect, err)
		}
	}
	return result, nil
}

func (driver *InvocationRuntimeDriver) recordTerminalRuntimeFailure(
	ctx context.Context,
	claim persistence.OperationClaim,
	effect persistence.EffectRecord,
	code string,
	cause error,
	finishWorkspace invocationWorkspaceFinish,
) error {
	result := map[string]any{"code": code, "status": "failed"}
	if _, err := driver.store.FailInvocationRuntimeAttempt(ctx, claim, effect, result); err != nil {
		return errors.Join(ErrAmbiguousEffect, cause, err)
	}
	if finishWorkspace != nil {
		if err := finishWorkspace(ctx, claim); err != nil {
			return errors.Join(ErrAmbiguousEffect, err)
		}
	}
	return errors.Join(ErrEffectTerminal, cause)
}
