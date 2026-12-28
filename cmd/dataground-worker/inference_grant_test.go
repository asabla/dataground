package main

import (
	"context"
	"errors"
	"testing"

	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/persistence"
	"github.com/asabla/dataground/internal/reconcile"
)

type inferenceGrantRecorder struct {
	uses []execution.ProviderCredentialUse
}

func (r *inferenceGrantRecorder) AuthorizeProviderCredentialUse(_ context.Context, use execution.ProviderCredentialUse) error {
	r.uses = append(r.uses, use)
	if len(r.uses) > 1 {
		return execution.ErrProviderCredentialUseDenied
	}
	return nil
}

func TestGovernedInferenceChecksCurrentGrantForExactTarget(t *testing.T) {
	cfg, _, _ := ownedWorkspaceFixture(t)
	scope := cfg.runtimeTarget()
	grants := &inferenceGrantRecorder{}
	check := governedInferenceCheck(scope, grants)
	target := persistence.InvocationRuntimeTarget{
		IsolationDomainID: scope.isolationDomainID, ServiceID: scope.serviceID, RevisionID: scope.revisionID,
		OperationID: "op_0123456789abcdefghij", RuntimeProfile: reconcile.CodexAppServerRuntimeProfileV1,
		ActorID: "actor", CorrelationID: "cor_0123456789abcdefghij",
	}
	for _, mutate := range []func(*persistence.InvocationRuntimeTarget){
		func(v *persistence.InvocationRuntimeTarget) { v.IsolationDomainID += "x" },
		func(v *persistence.InvocationRuntimeTarget) { v.ServiceID += "x" },
		func(v *persistence.InvocationRuntimeTarget) { v.RevisionID += "x" },
		func(v *persistence.InvocationRuntimeTarget) { v.RuntimeProfile = standalone0114Profile },
	} {
		changed := target
		mutate(&changed)
		if !errors.Is(check(t.Context(), changed), execution.ErrProviderCredentialUseDenied) || len(grants.uses) != 0 {
			t.Fatal("substituted scope reached grant lookup")
		}
	}
	if check(t.Context(), target) != nil || !errors.Is(check(t.Context(), target), execution.ErrProviderCredentialUseDenied) || len(grants.uses) != 2 {
		t.Fatal("grant decision was reused")
	}
	want := execution.ProviderCredentialUse{
		IsolationDomainID: scope.isolationDomainID, RevisionID: scope.revisionID, OperationID: target.OperationID, ActorID: target.ActorID, CorrelationID: target.CorrelationID,
		ProviderProfile: "codex", Purpose: "agent-inference", Phase: "effect",
	}
	for _, use := range grants.uses {
		if use != want {
			t.Fatal("wrong inference grant identity")
		}
	}
}
