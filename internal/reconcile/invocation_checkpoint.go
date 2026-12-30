package reconcile

import (
	"context"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/persistence"
	"github.com/asabla/dataground/internal/runtime/codex"
)

// SyntheticRecoveryWorker is a separately composed, offline-only supervisor.
// It has no turn driver. In particular a reserved invocation remains ambiguous
// even after the supervisor has successfully restored its native history.
type SyntheticRecoveryWorker struct {
	Scope     InvocationAuthorizationPolicyScope
	Readiness func(context.Context) error
}

func (w SyntheticRecoveryWorker) Vault(store *persistence.OfflineCheckpointStore, claim persistence.OperationClaim, effect persistence.EffectRecord, target authz.CheckpointTarget) (*codex.OfflineVault, error) {
	if store == nil || w.Scope.IsolationDomainID != claim.IsolationDomainID || w.Scope.ServiceID == "" || w.Scope.RevisionID == "" ||
		w.Readiness == nil || !invocationRuntimeEffectMatchesClaim(claim, effect) {
		return nil, ErrInvocationRuntimeTargetMismatch
	}
	bound, err := store.WithInvocationRecovery(claim, effect, target, w.authorize)
	if err != nil {
		return nil, err
	}
	return codex.NewWorkspaceVault(bound), nil
}

func (w SyntheticRecoveryWorker) authorize(ctx context.Context, repo persistence.InvocationCheckpointPolicyStore, target persistence.InvocationRuntimeTarget) ([32]byte, error) {
	if target.IsolationDomainID != w.Scope.IsolationDomainID || target.ServiceID != w.Scope.ServiceID || target.RevisionID != w.Scope.RevisionID {
		return [32]byte{}, ErrInvocationRuntimeTargetMismatch
	}
	request, err := (CodexInvocationRuntimeRequestBuilder{}).BuildInvocationRuntimeRequest(target)
	if err != nil {
		return [32]byte{}, err
	}
	if len(request.Artifacts) != 0 || len(request.OutputSchema) != 0 {
		return [32]byte{}, ErrInvocationRuntimeInputInvalid
	}
	source, err := NewDurableInvocationAuthorizationPolicySource(repo)
	if err != nil {
		return [32]byte{}, err
	}
	policy, err := source.ResolveInvocationAuthorizationPolicy(ctx, w.Scope)
	if err != nil {
		return [32]byte{}, err
	}
	snapshot, err := NewStaticInvocationAuthorizationPolicySource([]InvocationAuthorizationPolicy{policy})
	if err != nil {
		return [32]byte{}, err
	}
	authorizer, err := NewAuditedCedarInvocationAuthorizer(snapshot, repo)
	if err != nil {
		return [32]byte{}, err
	}
	if err := authorizer.AuthorizeInvocationRuntime(ctx, target, request); err != nil {
		return [32]byte{}, err
	}
	if err := w.Readiness(ctx); err != nil {
		return [32]byte{}, err
	}
	return policy.Digest, nil
}
