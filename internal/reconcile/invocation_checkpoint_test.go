package reconcile

import (
	"context"
	"errors"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
)

type recoveryPolicyStore struct {
	durablePolicyStoreStub
	invocationDecisionRecorderStub
}

func TestSyntheticRecoveryUsesCurrentAuditedPolicy(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	scope := InvocationAuthorizationPolicyScope{
		IsolationDomainID: identity.New("iso"), ServiceID: identity.New("svc"), RevisionID: identity.New("rev"),
	}
	target := codexRuntimeRequestTarget()
	target.OutputSchema = nil
	target.IsolationDomainID, target.ServiceID, target.RevisionID = scope.IsolationDomainID, scope.ServiceID, scope.RevisionID
	target.ActorID, target.CorrelationID = identity.New("usr"), identity.New("cor")
	target.InvocationID, target.OperationID = identity.New("inv"), identity.New("op")
	var store recoveryPolicyStore
	install := func(source string) [32]byte {
		t.Helper()
		p, err := NewInvocationAuthorizationPolicy(scope, "recovery", CanonicalInvocationCedarSchema(), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		store.record = persistence.InvocationAuthorizationPolicyRecord{
			Contract: p.Contract, IsolationDomainID: p.IsolationDomainID, ServiceID: p.ServiceID, RevisionID: p.RevisionID,
			PolicySetID: p.PolicySetID, PolicyDigest: p.Digest[:], Schema: p.Schema, Policies: p.Policies,
		}
		return p.Digest
	}
	ready := 0
	worker := SyntheticRecoveryWorker{Scope: scope, Readiness: func(context.Context) error { ready++; return nil }}
	permit := install(`permit(principal,action == DataGround::Action::"run",resource)
 when { context.runtime.approvalMode == "locked" && context.runtime.sandboxMode == "read-only" };`)
	digest, err := worker.authorize(ctx, &store, target)
	if err != nil || digest != permit || ready != 1 || len(store.records) != 1 {
		t.Fatal("missing authorized policy snapshot", err)
	}
	decision := store.records[0]
	if decision.ActorID != target.ActorID || decision.OperationID != target.OperationID || decision.CorrelationID != target.CorrelationID || decision.Action != authz.InvocationRun || decision.Outcome != authz.OutcomeAllowed {
		t.Fatal("wrong recovery decision attribution")
	}
	reject := func(candidate persistence.InvocationRuntimeTarget, want error) {
		t.Helper()
		if digest, err := worker.authorize(ctx, &store, candidate); !errors.Is(err, want) || digest != ([32]byte{}) || ready != 1 {
			t.Fatal("invalid recovery reached readiness or returned authority", err)
		}
	}
	changed := target
	changed.RevisionID = identity.New("rev")
	reject(changed, ErrInvocationRuntimeTargetMismatch)
	changed = target
	changed.RuntimeProfile = "reference/v1"
	reject(changed, ErrInvocationRuntimeProfileUnsupported)
	changed = target
	changed.OutputSchema = codexRuntimeRequestTarget().OutputSchema
	reject(changed, ErrInvocationRuntimeInputInvalid)
	if len(store.records) != 1 {
		t.Fatal("out-of-scope requests reached the evaluator")
	}
	store.invocationDecisionRecorderStub.err = errors.New("audit unavailable")
	reject(target, ErrInvocationAuthorizationPolicyUnavailable)
	store.invocationDecisionRecorderStub.err = nil
	install(`forbid(principal,action,resource);`)
	reject(target, ErrInvocationRuntimeDenied)
	if len(store.records) != 3 || store.records[2].Outcome != authz.OutcomeDenied {
		t.Fatal("missing durable denial")
	}
	store.durablePolicyStoreStub.err = persistence.ErrInvocationAuthorizationPolicyRecordMissing
	reject(target, ErrInvocationAuthorizationPolicyUnavailable)
}
