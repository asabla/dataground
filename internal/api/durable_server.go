package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/asabla/dataground/internal/authn"
	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/domain"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
	"github.com/asabla/dataground/internal/reconcile"
	"github.com/asabla/dataground/internal/reference"
	"github.com/jackc/pgx/v5"
)

const durableOperationDeadline = 15 * time.Minute

type DurableServer struct {
	retentionAuthorizer   authz.Authorizer
	publication           durablePublicationStore
	invocations           durableInvocationStore
	artifacts             durableArtifactStore
	audit                 durableResourceAuditReader
	operations            durableOperationReader
	workspaces            durableWorkspaceStore
	services              durableServiceStore
	discovery             durableResourceDiscoveryStore
	checkReadiness        func(context.Context) error
	publicationTarget     *persistence.DevelopmentPublicationInput
	publicationAuthorizer persistence.PublicationAuthorization
	dispatchTarget        *persistence.InvocationDispatchTarget
	approvals             durableInvocationApprovalResolver
	approvalReader        durableInvocationApprovalReader
	questions             durableInvocationQuestionStore
	questionAuthorizer    persistence.InvocationRuntimeQuestionAuthorizer
}

type durableInvocationApprovalResolver interface {
	ResolveCommand(
		context.Context,
		persistence.Idempotency,
		persistence.InvocationRuntimeApprovalResolution,
	) (persistence.CommandResult, error)
}

type durableInvocationApprovalReader interface {
	GetInvocationApproval(
		context.Context,
		string,
		string,
		string,
	) (domain.InvocationApproval, error)
}

func NewDurableHandler(
	repository *persistence.Repository,
	authenticator authn.Authenticator,
	authorizer authz.Authorizer,
	content ...DurableArtifactContentConfig,
) (http.Handler, error) {
	return newDurableHandler(repository, authenticator, authorizer, durableHandlerOptions{artifactContent: content})
}

func NewGovernedDurableHandler(
	ctx context.Context,
	repository *persistence.Repository,
	authenticator authn.Authenticator,
	authorizer authz.Authorizer,
	dispatchTarget persistence.InvocationDispatchTarget,
	content ...DurableArtifactContentConfig,
) (http.Handler, error) {
	if !dispatchTarget.Valid() {
		return nil, errors.New("governed invocation dispatch target is invalid")
	}
	if err := repository.RequireInvocationDispatchTarget(ctx, dispatchTarget); err != nil {
		return nil, err
	}
	return newDurableHandler(repository, authenticator, authorizer, durableHandlerOptions{dispatchTarget: &dispatchTarget, artifactContent: content})
}

// NewPublishingDurableHandler explicitly enables draft publication bootstrap.
// The ordinary governed constructor retains its published-target prerequisite.
func NewPublishingDurableHandler(ctx context.Context, repository *persistence.Repository, authenticator authn.Authenticator, authorizer authz.Authorizer, target persistence.DevelopmentPublicationInput, content ...DurableArtifactContentConfig) (http.Handler, error) {
	if err := repository.RequirePublicationDispatchTarget(ctx, target); err != nil {
		return nil, err
	}
	return newDurableHandler(repository, authenticator, authorizer, durableHandlerOptions{dispatchTarget: &target.Target, publicationTarget: &target, artifactContent: content})
}

func NewDurableDPoPBoundHandler(
	repository *persistence.Repository,
	authenticator authn.Authenticator,
	authorizer authz.Authorizer,
	binder *DPoPRequestBinder,
) (http.Handler, error) {
	if binder == nil {
		return nil, errors.New("DPoP request binder is required")
	}
	return newDurableHandler(repository, authenticator, authorizer, durableHandlerOptions{binder: binder})
}

func NewDurableRateLimitedDPoPHandler(
	repository *persistence.Repository,
	authenticator authn.Authenticator,
	authorizer authz.Authorizer,
	binder *DPoPRequestBinder,
	rateLimiter AuthenticationRateLimiter,
) (http.Handler, error) {
	if binder == nil {
		return nil, errors.New("DPoP request binder is required")
	}
	if rateLimiter == nil || isNilInterface(rateLimiter) {
		return nil, errors.New("authentication rate limiter is required")
	}
	return newDurableHandler(repository, authenticator, authorizer, durableHandlerOptions{binder: binder, rateLimiter: rateLimiter})
}

type durableHandlerOptions struct {
	binder            *DPoPRequestBinder
	rateLimiter       AuthenticationRateLimiter
	dispatchTarget    *persistence.InvocationDispatchTarget
	publicationTarget *persistence.DevelopmentPublicationInput
	artifactContent   []DurableArtifactContentConfig
}

func newDurableHandler(
	repository *persistence.Repository,
	authenticator authn.Authenticator,
	authorizer authz.Authorizer,
	options durableHandlerOptions,
) (http.Handler, error) {
	if repository == nil || !repository.Configured() {
		return nil, errors.New("durable repository is required")
	}
	protected, err := newProtectedRoute(authenticator, authorizer, options.binder, options.rateLimiter)
	if err != nil {
		return nil, err
	}
	dispatchTarget, publicationTarget := options.dispatchTarget, options.publicationTarget
	if dispatchTarget != nil && !dispatchTarget.Valid() {
		return nil, errors.New("governed invocation dispatch target is invalid")
	}
	if dispatchTarget != nil {
		clonedTarget := *dispatchTarget
		dispatchTarget = &clonedTarget
	}
	if publicationTarget != nil {
		if !publicationTarget.ValidReviewedInputs() || dispatchTarget == nil || publicationTarget.Target != *dispatchTarget {
			return nil, errors.New("publication dispatch configuration is invalid")
		}
		copy := *publicationTarget
		copy.ActorID, copy.CorrelationID = "", ""
		publicationTarget = &copy
	}
	policySource, err := reconcile.NewDurableInvocationAuthorizationPolicySource(repository)
	if err != nil {
		return nil, err
	}
	publicationAuthorizer, err := reconcile.NewPublicationAuthorizer(policySource, repository)
	if err != nil {
		return nil, err
	}
	invocationAuthorizer, err := reconcile.NewAuditedCedarInvocationAuthorizer(
		policySource,
		repository,
	)
	if err != nil {
		return nil, err
	}
	approvalResolver, err := reconcile.NewInvocationApprovalResolver(
		repository,
		invocationAuthorizer,
	)
	if err != nil {
		return nil, err
	}
	contentHandler, err := newArtifactContentHandler(repository, authorizer, options.artifactContent...)
	if err != nil {
		return nil, err
	}
	server := &DurableServer{
		retentionAuthorizer:   authorizer,
		dispatchTarget:        dispatchTarget,
		publicationTarget:     publicationTarget,
		publicationAuthorizer: publicationAuthorizer.AuthorizePublication,
		approvals:             approvalResolver,
		approvalReader:        repository,
		questions:             repository,
		questionAuthorizer:    invocationAuthorizer.AuthorizeInvocationQuestion,
		publication:           repository,
		invocations:           repository,
		artifacts:             repository,
		audit:                 repository,
		operations:            repository,
		workspaces:            repository,
		services:              repository,
		discovery:             repository,
		checkReadiness:        repository.Ready,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", healthHandler)
	mux.HandleFunc("GET /readyz", server.ready)
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/workspaces", protected(authz.CreateWorkspace, authz.IsolationDomain, "", server.createWorkspace))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/workspaces", protected(authz.ListWorkspaces, authz.IsolationDomain, "", server.listWorkspaces))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/workspaces/{workspaceId}", protected(authz.ReadWorkspace, authz.Workspace, "workspaceId", server.getWorkspace))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/workspaces/{workspaceId}/agent-services", protected(authz.CreateWorkspaceAgentService, authz.Workspace, "workspaceId", server.createAgentService))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/workspaces/{workspaceId}/agent-services", protected(authz.ListWorkspaceAgentServices, authz.Workspace, "workspaceId", server.listWorkspaceAgentServices))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations", protected(authz.ListScopeInvocations, authz.IsolationDomain, "", server.listScopeInvocations))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/artifacts", protected(authz.ListScopeArtifacts, authz.IsolationDomain, "", server.listScopeArtifacts))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/search", protected(authz.SearchResources, authz.IsolationDomain, "", server.searchResources))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/saved-resources", protected(authz.ListSavedResources, authz.IsolationDomain, "", server.listSavedResources))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/saved-resources", protected(authz.SetSavedResource, authz.IsolationDomain, "", server.setSavedResource))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/agent-services", protected(
		authz.ListAgentServices, authz.IsolationDomain, "", server.listAgentServices,
	))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/agent-services", protected(
		authz.CreateAgentService, authz.IsolationDomain, "", server.createAgentService,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/agent-services/{serviceId}", protected(
		authz.ReadAgentService, authz.AgentService, "serviceId", server.getAgentService,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/agent-services/{serviceId}/revisions", protected(
		authz.ListServiceRevisions, authz.AgentService, "serviceId", server.listServiceRevisions,
	))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/agent-services/{serviceId}/revisions", protected(
		authz.CreateServiceRevision, authz.AgentService, "serviceId", server.createServiceRevision,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/service-revisions/{revisionId}", protected(
		authz.ReadServiceRevision, authz.ServiceRevision, "revisionId", server.getServiceRevision,
	))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/service-revisions/{revisionId}/actions/publish", protected(
		authz.PublishServiceRevision, authz.ServiceRevision, "revisionId", server.publishServiceRevision,
	))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/service-revisions/{revisionId}/actions/retire", protected(
		authz.RetireServiceRevision, authz.ServiceRevision, "revisionId", server.retireServiceRevision,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/agent-services/{serviceId}/aliases", protected(
		authz.ListServiceAliases, authz.AgentService, "serviceId", server.listServiceAliases,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/agent-services/{serviceId}/aliases/{alias}", protected(
		authz.ReadServiceAlias, authz.AgentService, "serviceId", server.getServiceAlias,
	))
	mux.Handle("PUT /v1/isolation-domains/{isolationDomainId}/agent-services/{serviceId}/aliases/{alias}", protected(
		authz.AssignServiceAlias, authz.AgentService, "serviceId", server.assignServiceAlias,
	))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/agent-services/{serviceId}/aliases/{alias}/actions/withdraw", protected(
		authz.WithdrawServiceAlias, authz.AgentService, "serviceId", server.withdrawServiceAlias,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/agent-services/{serviceId}/invocations", protected(
		authz.ListInvocations, authz.AgentService, "serviceId", server.listInvocations,
	))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/agent-services/{serviceId}/invocations", protected(
		authz.InvokeAgentService, authz.AgentService, "serviceId", server.invokeAgentService,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}", protected(
		authz.ReadInvocation, authz.Invocation, "invocationId", server.getInvocation,
	))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/actions/cancel", protected(
		authz.CancelInvocation, authz.Invocation, "invocationId", server.cancelInvocation,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/approvals", protected(authz.ListInvocationApprovals, authz.Invocation, "invocationId", server.listInvocationApprovals))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/questions", protected(authz.ListInvocationQuestions, authz.Invocation, "invocationId", server.listInvocationQuestions))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/service-revisions/{revisionId}/audit", protected(authz.ReadServiceRevisionAudit, authz.ServiceRevision, "revisionId", server.readResourceAudit))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/audit", protected(authz.ReadInvocationAudit, authz.Invocation, "invocationId", server.readResourceAudit))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/questions/{questionId}", protected(authz.ReadInvocationQuestion, authz.InvocationQuestion, "questionId", server.getInvocationQuestion))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/questions/{questionId}/answers", protected(authz.AnswerInvocationQuestion, authz.InvocationQuestion, "questionId", server.answerInvocationQuestion))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/approvals/{approvalId}", protected(
		authz.ReadInvocationApproval, authz.InvocationApproval, "approvalId", server.getInvocationApproval,
	))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/approvals/{approvalId}", protected(
		authz.ResolveInvocationApproval, authz.InvocationApproval, "approvalId", server.resolveInvocationApproval,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/events", protected(
		authz.ReadInvocationEvents, authz.Invocation, "invocationId", server.streamInvocationEvents,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/workspace-retention", protected(authz.ReadWorkspaceRetention, authz.Invocation, "invocationId", server.readWorkspaceRetention))
	mux.Handle("POST /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/workspace-retention/recoveries", protected(authz.RequestWorkspaceRetentionRecovery, authz.Invocation, "invocationId", server.requestWorkspaceRetentionRecovery))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/artifacts", protected(
		authz.ListInvocationArtifacts, authz.Invocation, "invocationId", server.listInvocationArtifacts,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/artifacts/{artifactId}", protected(
		authz.ReadInvocationArtifact, authz.Artifact, "artifactId", server.getInvocationArtifact,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/artifacts/{artifactId}/content", protected(
		authz.ReadInvocationArtifactContent, authz.Artifact, "artifactId", contentHandler,
	))
	mux.Handle("GET /v1/isolation-domains/{isolationDomainId}/operations/{operationId}", protected(
		authz.ReadOperation, authz.Operation, "operationId", server.getOperation,
	))
	return mux, nil
}

func (server *DurableServer) ready(response http.ResponseWriter, request *http.Request) {
	if err := server.checkReadiness(request.Context()); err != nil {
		writeJSON(response, http.StatusServiceUnavailable, healthResponse{Status: "unavailable"})
		return
	}
	writeJSON(response, http.StatusOK, healthResponse{Status: "ok"})
}

func (server *DurableServer) listAgentServices(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	domainID, apiError := isolationDomain(request)
	if apiError != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: *apiError})
		return
	}
	limit, cursor, err := parseServiceListQuery(request.URL.RawQuery, domainID)
	if err != nil {
		status, body := invalidField("query", "Service-list search, limit or cursor is invalid.")
		writeJSON(response, status, body)
		return
	}
	var beforeCreatedAt *time.Time
	var beforeID string
	if cursor != nil {
		createdAt := cursor.CreatedAt
		beforeCreatedAt = &createdAt
		beforeID = cursor.ID
	}
	listed, err := server.services.ListServices(
		request.Context(), domainID, beforeCreatedAt, beforeID, limit, request.URL.Query().Get("q"),
	)
	if err != nil {
		writeJSON(response, http.StatusServiceUnavailable, ErrorEnvelope{Error: safeError(
			"SERVICE_LIST_UNAVAILABLE", "Agent services are temporarily unavailable.", true,
		)})
		return
	}
	page := agentServicePage{Items: listed.Items}
	if listed.HasMore {
		page.NextCursor, err = encodeServiceListCursor(listed.Items[len(listed.Items)-1], request.URL.Query().Get("q"))
		if err != nil {
			writeJSON(response, http.StatusServiceUnavailable, ErrorEnvelope{Error: safeError(
				"SERVICE_LIST_UNAVAILABLE", "Agent services are temporarily unavailable.", true,
			)})
			return
		}
	}
	writeJSON(response, http.StatusOK, page)
}

func (server *DurableServer) listServiceRevisions(response http.ResponseWriter, request *http.Request) {
	domainID, apiError := isolationDomain(request)
	if apiError != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: *apiError})
		return
	}
	limit, cursor, err := parseRevisionListQuery(request.URL.Query())
	if err != nil {
		status, body := invalidField("query", "Revision-list limit or cursor is invalid.")
		writeJSON(response, status, body)
		return
	}
	var beforeRevisionNumber *int
	var beforeID string
	if cursor != nil {
		revisionNumber := cursor.RevisionNumber
		beforeRevisionNumber = &revisionNumber
		beforeID = cursor.ID
	}
	listed, err := server.services.ListServiceRevisions(
		request.Context(), domainID, request.PathValue("serviceId"),
		beforeRevisionNumber, beforeID, limit,
	)
	if err != nil {
		var problem *persistence.DomainError
		if errors.As(err, &problem) && problem.Code == "RESOURCE_NOT_FOUND" {
			writeJSON(response, http.StatusNotFound, ErrorEnvelope{Error: APIError{
				Code: problem.Code, Message: problem.Message,
				CorrelationID: authenticatedCorrelationID(request), Retryable: false,
			}})
			return
		}
		writeJSON(response, http.StatusServiceUnavailable, ErrorEnvelope{Error: safeError(
			"REVISION_LIST_UNAVAILABLE", "Service revisions are temporarily unavailable.", true,
		)})
		return
	}
	page := serviceRevisionPage{Items: listed.Items}
	if listed.HasMore {
		page.NextCursor, err = encodeRevisionListCursor(listed.Items[len(listed.Items)-1])
		if err != nil {
			writeJSON(response, http.StatusServiceUnavailable, ErrorEnvelope{Error: safeError(
				"REVISION_LIST_UNAVAILABLE", "Service revisions are temporarily unavailable.", true,
			)})
			return
		}
	}
	writeJSON(response, http.StatusOK, page)
}

func (server *DurableServer) createAgentService(response http.ResponseWriter, request *http.Request) {
	server.mutate(response, request, func(domainID, actorID, correlationID string, body []byte) (persistence.CommandResult, error) {
		input, apiError := decodeBody[createAgentServiceRequest](body)
		if apiError != nil {
			return encodedError(http.StatusBadRequest, *apiError)
		}
		input.Name = strings.TrimSpace(input.Name)
		if input.Name == "" || len(input.Name) > 128 {
			return encodedResult(invalidField("name", "Name must contain between 1 and 128 characters."))
		}
		if len(input.Description) > 2048 {
			return encodedResult(invalidField("description", "Description must not exceed 2048 characters."))
		}
		workspaceID := request.PathValue("workspaceId")
		if workspaceID != "" && !workspaceIDPattern.MatchString(workspaceID) {
			return encodedResult(invalidField("workspaceId", "Workspace identifier is invalid."))
		}
		return server.services.CreateService(request.Context(), commandIdempotency(request, domainID, actorID, body), persistence.CreateServiceInput{
			WorkspaceID: workspaceID, ID: identity.New("svc"), Name: input.Name, Description: input.Description,
			ActorID: actorID, CorrelationID: correlationID,
		})
	})
}

func (server *DurableServer) createServiceRevision(response http.ResponseWriter, request *http.Request) {
	server.mutate(response, request, func(domainID, actorID, correlationID string, body []byte) (persistence.CommandResult, error) {
		input, apiError := decodeBody[createServiceRevisionRequest](body)
		if apiError != nil {
			return encodedError(http.StatusBadRequest, *apiError)
		}
		if strings.TrimSpace(input.RuntimeProfile) == "" || duplicateString(input.RequiredCapabilities) {
			return encodedResult(invalidField("runtimeProfile", "Runtime profile is required and capabilities must be unique."))
		}
		return server.services.CreateRevision(request.Context(), commandIdempotency(request, domainID, actorID, body), persistence.CreateRevisionInput{
			ID: identity.New("rev"), ServiceID: request.PathValue("serviceId"),
			RuntimeProfile: input.RuntimeProfile, RequiredCapabilities: input.RequiredCapabilities,
			InputSchema: input.InputSchema, OutputSchema: input.OutputSchema,
			ActorID: actorID, CorrelationID: correlationID,
		})
	})
}

func (server *DurableServer) publishServiceRevision(response http.ResponseWriter, request *http.Request) {
	server.mutate(response, request, func(domainID, actorID, correlationID string, body []byte) (persistence.CommandResult, error) {
		input, apiError := decodeBody[publishServiceRevisionRequest](body)
		if apiError != nil {
			return encodedError(http.StatusBadRequest, *apiError)
		}
		if target := server.publicationTarget; target != nil && target.Target.IsolationDomainID == domainID && target.Target.RevisionID == request.PathValue("revisionId") {
			if input.ExpectedVersion != target.ExpectedVersion {
				return persistence.CommandResult{}, &persistence.DomainError{Code: "VERSION_CONFLICT", Message: "The revision version does not match the reviewed publication."}
			}
			reviewed := *target
			reviewed.ActorID, reviewed.CorrelationID = actorID, correlationID
			result, err := server.publication.QueueAuthorizedDevelopmentPublication(request.Context(), commandIdempotency(request, domainID, actorID, body), reviewed, time.Now().UTC().Add(durableOperationDeadline), server.publicationAuthorizer)
			if err != nil {
				return persistence.CommandResult{}, publicationCommandError(err)
			}
			return result, nil
		}
		return server.publication.AcceptPublication(request.Context(), commandIdempotency(request, domainID, actorID, body), persistence.AcceptPublicationInput{
			RevisionID: request.PathValue("revisionId"), ExpectedVersion: input.ExpectedVersion,
			ActorID: actorID, CorrelationID: correlationID, Deadline: time.Now().UTC().Add(durableOperationDeadline),
		}, reference.Capabilities())
	})
}

func (server *DurableServer) assignServiceAlias(response http.ResponseWriter, request *http.Request) {
	server.mutate(response, request, func(domainID, actorID, correlationID string, body []byte) (persistence.CommandResult, error) {
		input, apiError := decodeBody[assignServiceAliasRequest](body)
		if apiError != nil {
			return encodedError(http.StatusBadRequest, *apiError)
		}
		alias := request.PathValue("alias")
		if len(alias) > 63 || !aliasPattern.MatchString(alias) {
			return encodedResult(invalidField("alias", "Alias is not valid."))
		}
		return server.services.AssignAlias(request.Context(), commandIdempotency(request, domainID, actorID, body), persistence.AssignAliasInput{
			ID: identity.New("als"), ServiceID: request.PathValue("serviceId"), Name: alias,
			RevisionID: input.RevisionID, ExpectedVersion: input.ExpectedVersion,
			ActorID: actorID, CorrelationID: correlationID,
		})
	})
}

func (server *DurableServer) getServiceAlias(response http.ResponseWriter, request *http.Request) {
	domainID, apiError := isolationDomain(request)
	if apiError != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: *apiError})
		return
	}
	aliasName := request.PathValue("alias")
	if len(aliasName) > 63 || !aliasPattern.MatchString(aliasName) {
		status, body := invalidField("alias", "Alias is not valid.")
		writeJSON(response, status, body)
		return
	}
	alias, err := server.services.GetServiceAlias(
		request.Context(), domainID, request.PathValue("serviceId"), aliasName,
	)
	if err != nil {
		var problem *persistence.DomainError
		if errors.As(err, &problem) &&
			(problem.Code == "RESOURCE_NOT_FOUND" || problem.Code == "SERVICE_ALIAS_NOT_FOUND") {
			writeJSON(response, http.StatusNotFound, ErrorEnvelope{Error: APIError{
				Code: problem.Code, Message: problem.Message,
				CorrelationID: authenticatedCorrelationID(request), Retryable: false,
			}})
			return
		}
		writeJSON(response, http.StatusServiceUnavailable, ErrorEnvelope{Error: safeError(
			"ALIAS_READ_UNAVAILABLE", "Service alias is temporarily unavailable.", true,
		)})
		return
	}
	writeJSON(response, http.StatusOK, alias)
}

func (server *DurableServer) invokeAgentService(response http.ResponseWriter, request *http.Request) {
	server.mutate(response, request, func(domainID, actorID, correlationID string, body []byte) (persistence.CommandResult, error) {
		input, apiError := decodeBody[invokeAgentServiceRequest](body)
		if apiError != nil {
			return encodedError(http.StatusBadRequest, *apiError)
		}
		if !aliasPattern.MatchString(input.Alias) || input.Input == nil {
			return encodedResult(invalidField("alias", "Alias and input are required."))
		}
		return server.invocations.AcceptInvocation(request.Context(), invocationCommandIdempotency(
			request, domainID, actorID, body, server.dispatchTarget,
		), persistence.AcceptInvocationInput{
			ID: identity.New("inv"), ServiceID: request.PathValue("serviceId"), Alias: input.Alias,
			Input: input.Input, ActorID: actorID, CorrelationID: correlationID,
			Deadline:       time.Now().UTC().Add(durableOperationDeadline),
			DispatchTarget: server.dispatchTarget,
		})
	})
}

func (server *DurableServer) cancelInvocation(response http.ResponseWriter, request *http.Request) {
	server.mutate(response, request, func(domainID, actorID, correlationID string, body []byte) (persistence.CommandResult, error) {
		input, apiError := decodeBody[cancelInvocationRequest](body)
		if apiError != nil {
			return encodedError(http.StatusBadRequest, *apiError)
		}
		if len(input.Reason) > 512 {
			return encodedResult(invalidField("reason", "Cancellation reason must not exceed 512 characters."))
		}
		return server.invocations.AcceptCancellation(request.Context(), commandIdempotency(request, domainID, actorID, body), persistence.AcceptCancellationInput{
			InvocationID: request.PathValue("invocationId"), ActorID: actorID, CorrelationID: correlationID,
		})
	})
}

func (server *DurableServer) resolveInvocationApproval(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	server.mutate(response, request, func(domainID, actorID, correlationID string, body []byte) (persistence.CommandResult, error) {
		input, apiError := decodeBody[resolveInvocationApprovalRequest](body)
		if apiError != nil {
			return encodedError(http.StatusBadRequest, *apiError)
		}
		if input.ExpectedVersion != 1 || (input.Decision != "approve" && input.Decision != "deny") {
			return encodedResult(invalidField(
				"decision",
				"Decision must be approve or deny and expectedVersion must be 1.",
			))
		}
		result, err := server.approvals.ResolveCommand(
			request.Context(),
			commandIdempotency(request, domainID, actorID, body),
			persistence.InvocationRuntimeApprovalResolution{
				IsolationDomainID: domainID,
				InvocationID:      request.PathValue("invocationId"),
				ApprovalID:        request.PathValue("approvalId"),
				ExpectedVersion:   input.ExpectedVersion,
				Decision:          input.Decision,
				ActorID:           actorID,
				CorrelationID:     correlationID,
			},
		)
		if err != nil {
			return persistence.CommandResult{}, invocationApprovalCommandError(err)
		}
		return result, nil
	})
}

func invocationApprovalCommandError(err error) error {
	var problem *persistence.DomainError
	if errors.As(err, &problem) {
		return problem
	}
	switch {
	case errors.Is(err, persistence.ErrInvocationRuntimeApprovalMissing):
		return &persistence.DomainError{
			Code: "RESOURCE_NOT_FOUND", Message: "Invocation approval was not found.",
		}
	case errors.Is(err, persistence.ErrInvocationRuntimeApprovalExpired):
		return &persistence.DomainError{Code: "INVOCATION_APPROVAL_EXPIRED", Message: "Invocation approval has expired or closed."}
	case errors.Is(err, persistence.ErrInvocationRuntimeApprovalConflict):
		return &persistence.DomainError{
			Code: "INVOCATION_APPROVAL_CONFLICT", Message: "Invocation approval cannot be resolved in its current state.",
		}
	case errors.Is(err, persistence.ErrInvocationRuntimeApprovalInvalid),
		errors.Is(err, reconcile.ErrInvocationApprovalInvalid),
		errors.Is(err, reconcile.ErrInvocationAuthorizationInvalid):
		return &persistence.DomainError{
			Code: "INVALID_INVOCATION_APPROVAL", Message: "Invocation approval resolution is invalid.",
		}
	case errors.Is(err, reconcile.ErrInvocationApprovalDenied):
		return &persistence.DomainError{
			Code: "INVOCATION_APPROVAL_FORBIDDEN", Message: "The invocation policy denied this approval resolution.",
		}
	default:
		return &persistence.DomainError{
			Code:      "INVOCATION_APPROVAL_UNAVAILABLE",
			Message:   "Invocation approval resolution is temporarily unavailable.",
			Retryable: true,
		}
	}
}

func (server *DurableServer) getInvocation(response http.ResponseWriter, request *http.Request) {
	domainID, apiError := isolationDomain(request)
	if apiError != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: *apiError})
		return
	}
	value, err := server.invocations.GetInvocation(request.Context(), domainID, request.PathValue("invocationId"))
	if err != nil {
		server.writeReadError(response, err, "Invocation was not found.")
		return
	}
	writeJSON(response, http.StatusOK, value)
}

func (server *DurableServer) getOperation(response http.ResponseWriter, request *http.Request) {
	domainID, apiError := isolationDomain(request)
	if apiError != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: *apiError})
		return
	}
	value, err := server.operations.GetOperation(request.Context(), domainID, request.PathValue("operationId"))
	if err != nil {
		server.writeReadError(response, err, "Operation was not found.")
		return
	}
	writeJSON(response, http.StatusOK, value)
}

func (server *DurableServer) getInvocationApproval(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	domainID, apiError := isolationDomain(request)
	if apiError != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: *apiError})
		return
	}
	value, err := server.approvalReader.GetInvocationApproval(
		request.Context(), domainID, request.PathValue("invocationId"), request.PathValue("approvalId"),
	)
	if err != nil {
		switch {
		case errors.Is(err, persistence.ErrInvocationRuntimeApprovalMissing):
			status, body := notFound("Invocation approval was not found.")
			writeJSON(response, status, body)
		case errors.Is(err, persistence.ErrInvocationRuntimeApprovalInvalid):
			status, body := invalidField("path", "Invocation or approval identifier is invalid.")
			writeJSON(response, status, body)
		default:
			writeJSON(response, http.StatusServiceUnavailable, ErrorEnvelope{Error: safeError(
				"INVOCATION_APPROVAL_UNAVAILABLE",
				"Invocation approval is temporarily unavailable.",
				true,
			)})
		}
		return
	}
	writeJSON(response, http.StatusOK, value)
}

func (server *DurableServer) getInvocationArtifact(response http.ResponseWriter, request *http.Request) {
	domainID, apiError := isolationDomain(request)
	if apiError != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: *apiError})
		return
	}
	value, err := server.artifacts.GetArtifact(
		request.Context(), domainID, request.PathValue("invocationId"), request.PathValue("artifactId"),
	)
	if err != nil {
		server.writeReadError(response, err, "Artifact was not found.")
		return
	}
	writeJSON(response, http.StatusOK, value)
}

func (server *DurableServer) streamInvocationEvents(response http.ResponseWriter, request *http.Request) {
	domainID, apiError := isolationDomain(request)
	if apiError != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: *apiError})
		return
	}
	limit, err := parseEventReplayLimit(request.URL.RawQuery)
	if err != nil {
		status, body := invalidField("query", "Event replay limit must be an integer from 1 to 500.")
		writeJSON(response, status, body)
		return
	}
	cursor, err := parseCursor(request.Header.Get("Last-Event-ID"))
	if err != nil {
		status, value := invalidField("Last-Event-ID", "Event cursor must be a non-negative integer.")
		writeJSON(response, status, value)
		return
	}
	var events []EventEnvelope
	if limit == 0 {
		events, err = server.invocations.ListEvents(request.Context(), domainID, request.PathValue("invocationId"), cursor)
	} else {
		events, err = server.invocations.ListEventsBounded(request.Context(), domainID, request.PathValue("invocationId"), cursor, limit+1)
	}
	if err != nil {
		server.writeReadError(response, err, "Invocation was not found.")
		return
	}
	writeInvocationEventReplay(response, events, cursor, limit)
}

func (server *DurableServer) mutate(
	response http.ResponseWriter,
	request *http.Request,
	command func(string, string, string, []byte) (persistence.CommandResult, error),
) {
	actorID := authenticatedActorID(request)
	if actorID == "" {
		writeJSON(response, http.StatusServiceUnavailable, ErrorEnvelope{Error: safeError("AUTHENTICATION_UNAVAILABLE", "Authentication is temporarily unavailable.", true)})
		return
	}
	domainID, apiError := isolationDomain(request)
	if apiError != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: *apiError})
		return
	}
	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(response, http.StatusUnsupportedMediaType, ErrorEnvelope{Error: safeError("UNSUPPORTED_MEDIA_TYPE", "Content-Type must be application/json.", false)})
		return
	}
	if !idempotencyKeyPattern.MatchString(request.Header.Get("Idempotency-Key")) {
		status, value := invalidField("Idempotency-Key", "A valid idempotency key is required.")
		writeJSON(response, status, value)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(response, request.Body, maximumRequestBytes))
	if err != nil {
		writeJSON(response, http.StatusBadRequest, ErrorEnvelope{Error: safeError("INVALID_REQUEST", "Request body is invalid or too large.", false)})
		return
	}
	correlationID := authenticatedCorrelationID(request)
	if correlationID == "" {
		writeJSON(response, http.StatusServiceUnavailable, ErrorEnvelope{Error: safeError(
			"AUTHORIZATION_UNAVAILABLE",
			"Authorization is temporarily unavailable.",
			true,
		)})
		return
	}
	result, err := command(domainID, actorID, correlationID, body)
	if err != nil {
		server.writeCommandError(response, err, correlationID)
		return
	}
	writeRawJSON(response, result.Status, result.Body)
}

func commandIdempotency(request *http.Request, domainID, actorID string, body []byte) persistence.Idempotency {
	return persistence.Idempotency{
		IsolationDomainID: domainID, Method: request.Method, Path: request.URL.EscapedPath(),
		Key: request.Header.Get("Idempotency-Key"), RequestDigest: authenticatedRequestDigest(actorID, body),
	}
}

func invocationCommandIdempotency(
	request *http.Request,
	domainID string,
	actorID string,
	body []byte,
	dispatchTarget *persistence.InvocationDispatchTarget,
) persistence.Idempotency {
	idempotency := commandIdempotency(request, domainID, actorID, body)
	if dispatchTarget == nil {
		return idempotency
	}
	digest := sha256.New()
	_, _ = digest.Write(idempotency.RequestDigest[:])
	for _, value := range []string{
		dispatchTarget.IsolationDomainID,
		dispatchTarget.ServiceID,
		dispatchTarget.RevisionID,
		dispatchTarget.RuntimeProfile,
	} {
		_, _ = digest.Write([]byte{0})
		_, _ = digest.Write([]byte(value))
	}
	copy(idempotency.RequestDigest[:], digest.Sum(nil))
	return idempotency
}

func (server *DurableServer) writeCommandError(response http.ResponseWriter, err error, correlationID string) {
	var problem *persistence.DomainError
	if errors.As(err, &problem) {
		status := http.StatusConflict
		if problem.Code == "RESOURCE_NOT_FOUND" {
			status = http.StatusNotFound
		} else if problem.Code == "COMMAND_IN_PROGRESS" ||
			problem.Code == "PUBLICATION_UNAVAILABLE" || problem.Code == "INVOCATION_APPROVAL_UNAVAILABLE" || problem.Code == "INVOCATION_QUESTION_UNAVAILABLE" {
			status = http.StatusServiceUnavailable
		} else if problem.Code == "PUBLICATION_FORBIDDEN" || problem.Code == "INVOCATION_APPROVAL_FORBIDDEN" || problem.Code == "INVOCATION_QUESTION_FORBIDDEN" {
			status = http.StatusForbidden
		} else if problem.Code == "INVALID_INVOCATION_APPROVAL" || problem.Code == "INVALID_INVOCATION_QUESTION" || problem.Code == "INVOCATION_INPUT_INVALID" {
			status = http.StatusBadRequest
		} else if problem.Code == "INVOCATION_QUESTION_EXPIRED" || problem.Code == "INVOCATION_APPROVAL_EXPIRED" {
			status = http.StatusGone
		}
		writeJSON(response, status, ErrorEnvelope{Error: APIError{
			Code: problem.Code, Message: problem.Message, CorrelationID: correlationID, Retryable: problem.Retryable,
		}})
		return
	}
	writeJSON(response, http.StatusInternalServerError, ErrorEnvelope{Error: APIError{
		Code: "INTERNAL_ERROR", Message: "The command could not be committed.", CorrelationID: correlationID, Retryable: true,
	}})
}

func (server *DurableServer) writeReadError(response http.ResponseWriter, err error, message string) {
	if errors.Is(err, pgx.ErrNoRows) {
		status, value := notFound(message)
		writeJSON(response, status, value)
		return
	}
	writeJSON(response, http.StatusInternalServerError, ErrorEnvelope{Error: safeError("INTERNAL_ERROR", "The resource could not be read.", true)})
}

func encodedError(status int, apiError APIError) (persistence.CommandResult, error) {
	body, err := json.Marshal(ErrorEnvelope{Error: apiError})
	return persistence.CommandResult{Status: status, Body: body}, err
}

func encodedResult(status int, value any) (persistence.CommandResult, error) {
	body, err := json.Marshal(value)
	return persistence.CommandResult{Status: status, Body: body}, err
}

func publicationCommandError(err error) error {
	var problem *persistence.DomainError
	if errors.As(err, &problem) {
		return problem
	}
	if errors.Is(err, reconcile.ErrPublicationAuthorizationDenied) {
		return &persistence.DomainError{Code: "PUBLICATION_FORBIDDEN", Message: "The revision policy denied publication."}
	}
	return &persistence.DomainError{Code: "PUBLICATION_UNAVAILABLE", Message: "Governed publication is temporarily unavailable.", Retryable: true}
}
