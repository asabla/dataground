package api

import (
	"context"
	"time"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/domain"
	"github.com/asabla/dataground/internal/persistence"
)

// Route ports describe durable operations at the HTTP boundary. Repository
// methods retain transaction, authorization callback and idempotency ownership.
type durablePublicationStore interface {
	AcceptPublication(ctx context.Context, idempotency persistence.Idempotency, input persistence.AcceptPublicationInput, supportedCapabilities map[string]string) (persistence.CommandResult, error)
	QueueAuthorizedDevelopmentPublication(ctx context.Context, idem persistence.Idempotency, input persistence.DevelopmentPublicationInput, deadline time.Time, authorize persistence.PublicationAuthorization) (persistence.CommandResult, error)
	RetireRevision(ctx context.Context, idempotency persistence.Idempotency, input persistence.RetireRevisionInput) (persistence.CommandResult, error)
}

type durableInvocationStore interface {
	AcceptInvocation(ctx context.Context, idempotency persistence.Idempotency, input persistence.AcceptInvocationInput) (persistence.CommandResult, error)
	AcceptCancellation(ctx context.Context, idempotency persistence.Idempotency, input persistence.AcceptCancellationInput) (persistence.CommandResult, error)
	GetInvocation(ctx context.Context, isolationDomainID string, invocationID string) (domain.Invocation, error)
	ListEvents(ctx context.Context, isolationDomainID string, invocationID string, after uint64) ([]domain.EventEnvelope, error)
	ListEventsBounded(ctx context.Context, isolationDomainID, invocationID string, after uint64, limit int) ([]domain.EventEnvelope, error)
	ListInvocations(ctx context.Context, isolationDomainID, serviceID string, beforeCreatedAt *time.Time, beforeID string, limit int) (persistence.InvocationListPage, error)
	ListScopeInvocations(ctx context.Context, scope, state string, before *time.Time, beforeID string, limit int) (persistence.ScopeInvocationListPage, error)
	ListInvocationApprovals(ctx context.Context, isolationDomainID, invocationID string, beforeCreatedAt *time.Time, beforeID string, limit int) (persistence.InvocationApprovalListPage, error)
	ListInvocationQuestions(ctx context.Context, isolationDomainID, invocationID string, beforeCreatedAt *time.Time, beforeID string, limit int) (persistence.InvocationQuestionListPage, error)
	ReadWorkspaceRetention(ctx context.Context, scope, invocationID string) (domain.WorkspaceRetention, error)
	RequestWorkspaceRetentionRecovery(ctx context.Context, idempotency persistence.Idempotency, input persistence.RequestWorkspaceRetentionRecoveryInput) (persistence.CommandResult, error)
}

type durableArtifactStore interface {
	GetArtifact(ctx context.Context, isolationDomainID string, invocationID string, artifactID string) (domain.ArtifactDescriptor, error)
	ListInvocationArtifacts(ctx context.Context, isolationDomainID, invocationID string, beforeCreatedAt *time.Time, beforeID string, limit int) (persistence.InvocationArtifactListPage, error)
	ListScopeArtifacts(ctx context.Context, scope, state string, before *time.Time, beforeID string, limit int) (persistence.ScopeArtifactListPage, error)
}

type durableResourceAuditReader interface {
	ReadResourceAudit(ctx context.Context, principal authn.Principal, scope, kind, id, correlation, cursor string, limit int) (domain.ResourceAuditPage, error)
}

type durableOperationReader interface {
	GetOperation(ctx context.Context, isolationDomainID string, operationID string) (domain.Operation, error)
}

type durableWorkspaceStore interface {
	CreateWorkspace(ctx context.Context, idempotency persistence.Idempotency, input persistence.CreateWorkspaceInput) (persistence.CommandResult, error)
	GetWorkspace(ctx context.Context, scope, id string) (domain.Workspace, error)
	ListWorkspaces(ctx context.Context, isolationDomainID string, beforeCreatedAt *time.Time, beforeID string, limit int, query string) (persistence.WorkspaceListPage, error)
	ListWorkspaceServices(ctx context.Context, scope, workspaceID string, beforeCreatedAt *time.Time, beforeID string, limit int, query string) (persistence.ServiceListPage, error)
}

type durableServiceStore interface {
	CreateService(ctx context.Context, idempotency persistence.Idempotency, input persistence.CreateServiceInput) (persistence.CommandResult, error)
	GetService(ctx context.Context, isolationDomainID, serviceID string) (domain.AgentService, error)
	ListServices(ctx context.Context, isolationDomainID string, beforeCreatedAt *time.Time, beforeID string, limit int, query string) (persistence.ServiceListPage, error)
	CreateRevision(ctx context.Context, idempotency persistence.Idempotency, input persistence.CreateRevisionInput) (persistence.CommandResult, error)
	GetServiceRevision(ctx context.Context, isolationDomainID, revisionID string) (domain.ServiceRevision, error)
	ListServiceRevisions(ctx context.Context, isolationDomainID string, serviceID string, beforeRevisionNumber *int, beforeID string, limit int) (persistence.ServiceRevisionListPage, error)
	AssignAlias(ctx context.Context, idempotency persistence.Idempotency, input persistence.AssignAliasInput) (persistence.CommandResult, error)
	WithdrawAlias(ctx context.Context, idempotency persistence.Idempotency, input persistence.WithdrawAliasInput) (persistence.CommandResult, error)
	GetServiceAlias(ctx context.Context, isolationDomainID string, serviceID string, name string) (domain.ServiceAlias, error)
	ListServiceAliases(ctx context.Context, isolationDomainID, serviceID, afterName string, limit int) (persistence.ServiceAliasListPage, error)
}

type durableResourceDiscoveryStore interface {
	ListSavedResources(ctx context.Context, scope string, owner persistence.SavedResourceOwner, before *time.Time, beforeID string, limit int) (persistence.SavedResourcePage, error)
	SetSavedResource(ctx context.Context, idempotency persistence.Idempotency, input persistence.SetSavedResourceInput) (persistence.CommandResult, error)
	SearchResources(ctx context.Context, scope, query, kind string, before *time.Time, beforeID string, limit int) (persistence.ResourceSearchPage, error)
}
