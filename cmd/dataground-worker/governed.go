package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/asabla/dataground/internal/artifact"
	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/execution/openshell"
	executionpostgres "github.com/asabla/dataground/internal/execution/postgres"
	"github.com/asabla/dataground/internal/execution/s3store"
	"github.com/asabla/dataground/internal/persistence"
	"github.com/asabla/dataground/internal/reconcile"
	dgruntime "github.com/asabla/dataground/internal/runtime"
	"github.com/asabla/dataground/internal/runtime/codex"
	"github.com/asabla/dataground/internal/security/canaryprofile"
	"github.com/asabla/dataground/internal/workspace"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	workerModeReference           = "reference"
	workerModeGovernedDevelopment = "governed-development"
	referenceRuntimeProfile       = "reference/v1"

	governedOpenShellVersion       = canaryprofile.OpenShellVersion
	governedGatewayDriver          = "docker"
	governedProviderProfile        = "codex"
	governedGatewayEndpoint        = "http://127.0.0.1:8080"
	governedSandboxImage           = "ghcr.io/nvidia/openshell-community/sandboxes/base@sha256:aeef1c63f00e2913ea002ccb3aaf925f338b5c5d70e63576f0d95c16a138044e"
	governedEnforcementDigest      = "sha256:a193c3421b98a1640aa099d91b528beaee91af2a14980ba423ac3050c40649a9"
	governedRuntimeLeaseDuration   = 30 * time.Second
	governedRuntimeRenewInterval   = 10 * time.Second
	maximumConfiguredArtifactBytes = 1 << 30
)

type environmentLookup func(string) (string, bool)

type workerConfig struct {
	workspacePlanDigest      string
	workspaceGrantGeneration int64
	waitForPublication       bool
	mode                     string
	isolationDomainID        string
	gatewayID                string
	gatewayEndpoint          string
	openShellBinary          string
	policyWorkspace          string
	exportWorkspace          string
	s3Endpoint               string
	s3Bucket                 string
	s3RequestTimeout         time.Duration
	maximumArtifactBytes     int64
	certification            runtimeCertificationConfig
	localAcceptance          *localRuntimeAcceptanceConfig
}

type workerResources struct {
	policyWorkspace   *openshell.PolicyWorkspace
	exportWorkspace   *openshell.ExportWorkspace
	readiness         runtimeCertificationReadiness
	interactionExpiry *interactionExpiryOwner
	runtimeAcceptance *localRuntimeAcceptanceChecker
}

type governedExecutionPlanStore struct {
	workspacePlanDigest string
	execution.ExecutionPlanStore
	readiness         runtimeCertificationReadiness
	target            runtimeCertificationTarget
	candidateImage    string
	acceptanceProfile string
}

type governedCodexRuntimeRequestBuilder struct {
	workspaceSource bool
	delegate        reconcile.CodexInvocationRuntimeRequestBuilder
	model           string
}

// The governed provider installs literal credential-key placeholders. Native
// account discovery does not select that bridge and must not be a fallback.
type governedCodexRuntimeAdapterFactory struct{}

func (governedCodexRuntimeAdapterFactory) New(session execution.RuntimeSession) (reconcile.InvocationRuntimeAdapter, error) {
	return codex.NewOpenShellProvider(session)
}

func (builder governedCodexRuntimeRequestBuilder) BuildInvocationRuntimeRequest(
	target persistence.InvocationRuntimeTarget,
) (dgruntime.StartRequest, error) {
	request, err := builder.delegate.BuildInvocationRuntimeRequest(target)
	if err != nil {
		return dgruntime.StartRequest{}, err
	}
	for _, artifact := range request.Artifacts {
		if !strings.HasPrefix(artifact.SandboxPath, "/sandbox/") || (builder.workspaceSource && !strings.HasPrefix(artifact.SandboxPath, "/sandbox/workspace/")) {
			return dgruntime.StartRequest{}, reconcile.ErrInvocationRuntimeInputInvalid
		}
	}
	if len(request.Artifacts) > 0 {
		// OpenShell exports only beneath /sandbox; Codex must use that same
		// workspace for its native workspace-write permission boundary.
		request.WorkingDir = "/sandbox"
	}
	if builder.workspaceSource {
		request.WorkingDir = "/sandbox/workspace"
		request.SandboxMode = dgruntime.SandboxWorkspaceWrite
	}
	request.ApprovalMode = dgruntime.ApprovalInteractive
	request.Model = builder.model
	return request, nil
}

type durableProviderCredentialAuthorizer struct {
	repository *persistence.Repository
}

func (authorizer durableProviderCredentialAuthorizer) AuthorizeProviderCredentialUse(
	ctx context.Context,
	use execution.ProviderCredentialUse,
) error {
	if authorizer.repository == nil {
		return execution.ErrProviderCredentialUseDenied
	}
	err := authorizer.repository.AuthorizeProviderCredentialUse(ctx, persistence.ProviderCredentialUse{
		Contract:          persistence.ProviderCredentialAuthorizationContract,
		IsolationDomainID: use.IsolationDomainID,
		RevisionID:        use.RevisionID,
		OperationID:       use.OperationID,
		ProviderProfile:   use.ProviderProfile,
		Purpose:           use.Purpose,
		Phase:             use.Phase,
		ActorID:           use.ActorID,
		CorrelationID:     use.CorrelationID,
	})
	if errors.Is(err, persistence.ErrProviderCredentialUnauthorized) {
		return errors.Join(execution.ErrProviderCredentialUseDenied, err)
	}
	return err
}

func (store governedExecutionPlanStore) GetExecutionPlan(
	ctx context.Context,
	isolationDomainID string,
	revisionID string,
) (execution.ExecutionPlan, error) {
	if isolationDomainID != store.target.isolationDomainID || revisionID != store.target.revisionID {
		return execution.ExecutionPlan{}, execution.ErrExecutionPlanRevisionMismatch
	}
	if err := store.readiness.Check(ctx); err != nil {
		return execution.ExecutionPlan{}, err
	}
	plan, err := store.ExecutionPlanStore.GetExecutionPlan(ctx, isolationDomainID, revisionID)
	if err != nil {
		return execution.ExecutionPlan{}, err
	}
	if plan.IsolationDomainID != isolationDomainID || plan.RevisionID != revisionID || !store.validPlan(plan) {
		return execution.ExecutionPlan{}, execution.ErrExecutionPlanRevisionMismatch
	}
	return plan, nil
}

func validGovernedDevelopmentPlan(plan execution.ExecutionPlan, candidateImage, acceptanceProfile string) bool {
	image, enforcement := governedSandboxImage, governedEnforcementDigest
	if candidateImage != "" {
		if !localCandidateImagePattern.MatchString(candidateImage) {
			return false
		}
		image = candidateImage
		switch acceptanceProfile {
		case localRuntimeProfile:
			enforcement = localEnforcementDigest
		case strictLocalRuntimeProfile:
			enforcement = strictLocalEnforcementDigest
		default:
			return false
		}
	}
	if candidateImage == "" && acceptanceProfile != "" {
		return false
	}
	return plan.SchemaVersion == execution.ExecutionPlanSchemaV1 && plan.WorkspaceSource == nil && plan.RuntimeProfile == reconcile.CodexAppServerRuntimeProfileV1 &&
		plan.ImageReference == image &&
		plan.EnforcementBundleDigest == enforcement &&
		slices.Equal(plan.ProviderProfiles, []string{governedProviderProfile}) &&
		slices.Equal(plan.RequiredCapabilities, []string{reconcile.CodexAppServerRuntimeProfileV1})
}

type scopedReconcileStore interface {
	reconcile.Store
	ClaimNextForRuntimeProfile(
		context.Context,
		string,
		string,
		string,
		time.Duration,
	) (*persistence.OperationClaim, error)
	ClaimNextForServiceRevision(
		context.Context,
		string,
		string,
		string,
		string,
		string,
		time.Duration,
	) (*persistence.OperationClaim, error)
}

type referenceScopedReconcileStore struct {
	scopedReconcileStore
}

func (store *referenceScopedReconcileStore) ClaimNext(
	ctx context.Context,
	kind string,
	workerID string,
	leaseDuration time.Duration,
) (*persistence.OperationClaim, error) {
	return store.ClaimNextForRuntimeProfile(
		ctx,
		kind,
		referenceRuntimeProfile,
		workerID,
		leaseDuration,
	)
}

type isolationScopedReconcileStore struct {
	scopedReconcileStore
	target runtimeCertificationTarget
}

func (store *isolationScopedReconcileStore) ClaimNext(
	ctx context.Context,
	kind string,
	workerID string,
	leaseDuration time.Duration,
) (*persistence.OperationClaim, error) {
	return store.ClaimNextForServiceRevision(
		ctx,
		kind,
		store.target.isolationDomainID,
		store.target.serviceID,
		store.target.revisionID,
		workerID,
		leaseDuration,
	)
}

func workerReconcileStore(
	repository scopedReconcileStore,
	config workerConfig,
) reconcile.Store {
	if config.mode == workerModeGovernedDevelopment {
		return &isolationScopedReconcileStore{
			scopedReconcileStore: repository,
			target:               config.runtimeTarget(),
		}
	}
	return &referenceScopedReconcileStore{scopedReconcileStore: repository}
}

func (resources *workerResources) Ready(ctx context.Context) error {
	if resources == nil || resources.readiness == nil {
		return nil
	}
	return resources.readiness.Check(ctx)
}

func (resources *workerResources) Close() error {
	if resources == nil {
		return nil
	}
	resources.interactionExpiry.Close()
	var exportErr, policyErr, acceptanceErr error
	if resources.exportWorkspace != nil {
		exportErr = resources.exportWorkspace.Close()
	}
	if resources.policyWorkspace != nil {
		policyErr = resources.policyWorkspace.Close()
	}
	if resources.runtimeAcceptance != nil {
		acceptanceErr = resources.runtimeAcceptance.Close()
	}
	return errors.Join(exportErr, policyErr, acceptanceErr)
}

func loadWorkerConfig(lookup environmentLookup) (workerConfig, error) {
	mode, _ := lookup("DATAGROUND_WORKER_MODE")
	if mode == "" {
		mode = workerModeReference
	}
	config := workerConfig{mode: mode}
	// This is an assertion of the supported release, not an override. Until the
	// new evidence is accepted, neither smoke receipts nor local acceptance
	// profiles authorize a different OpenShell release.
	if version, configured := lookup("DATAGROUND_OPENSHELL_EXPECTED_VERSION"); configured {
		if mode != workerModeGovernedDevelopment || version != governedOpenShellVersion {
			return workerConfig{}, errors.New("DATAGROUND_OPENSHELL_EXPECTED_VERSION must match the accepted governed development release")
		}
	}
	if value, configured := lookup(waitForPublicationEnvironment); configured {
		if mode != workerModeGovernedDevelopment || (value != "true" && value != "false") {
			return workerConfig{}, errors.New("publication waiting requires governed-development mode and an explicit true or false value")
		}
		config.waitForPublication = value == "true"
	}
	if mode == workerModeReference {
		if err := config.loadWorkspacePins(lookup); err != nil {
			return workerConfig{}, err
		}
		return config, nil
	}
	if mode != workerModeGovernedDevelopment {
		return workerConfig{}, fmt.Errorf("unsupported DATAGROUND_WORKER_MODE %q", mode)
	}

	var err error
	if config.isolationDomainID, err = requiredEnvironment(lookup, "DATAGROUND_DEVELOPMENT_ISOLATION_DOMAIN_ID"); err != nil {
		return workerConfig{}, err
	}
	profile, found := lookup("DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE")
	switch {
	case !found || profile == governedCertificationProfile:
		config.certification, err = loadRuntimeCertificationConfig(lookup)
	case profile == localRuntimeProfile || profile == strictLocalRuntimeProfile || profile == workspaceLocalRuntimeProfile || profile == ownedWorkspaceRuntimeProfile:
		config.localAcceptance, err = loadLocalRuntimeAcceptanceConfig(lookup)
	default:
		return workerConfig{}, errors.New("unsupported development runtime profile")
	}
	if err != nil {
		return workerConfig{}, err
	}
	if err := config.loadWorkspacePins(lookup); err != nil {
		return workerConfig{}, err
	}
	if config.runtimeTarget().isolationDomainID != config.isolationDomainID {
		return workerConfig{}, ErrRuntimeCertificationScopeMismatch
	}
	if config.gatewayID, err = requiredEnvironment(lookup, "DATAGROUND_OPENSHELL_GATEWAY_ID"); err != nil {
		return workerConfig{}, err
	}
	if config.gatewayEndpoint, err = requiredEnvironment(lookup, "DATAGROUND_OPENSHELL_GATEWAY_ENDPOINT"); err != nil {
		return workerConfig{}, err
	}
	if err := requireLoopbackHTTPOrigin(config.gatewayEndpoint); err != nil {
		return workerConfig{}, fmt.Errorf("DATAGROUND_OPENSHELL_GATEWAY_ENDPOINT: %w", err)
	}
	if config.gatewayEndpoint != governedGatewayEndpoint {
		return workerConfig{}, fmt.Errorf(
			"DATAGROUND_OPENSHELL_GATEWAY_ENDPOINT must match the pinned development endpoint %q",
			governedGatewayEndpoint,
		)
	}
	config.openShellBinary = "openshell"
	if value, found := lookup("DATAGROUND_OPENSHELL_BINARY"); found {
		if value == "" {
			return workerConfig{}, errors.New("DATAGROUND_OPENSHELL_BINARY must not be empty")
		}
		config.openShellBinary = value
	}
	if config.policyWorkspace, err = requiredEnvironment(lookup, "DATAGROUND_OPENSHELL_POLICY_WORKSPACE"); err != nil {
		return workerConfig{}, err
	}
	if config.exportWorkspace, err = requiredEnvironment(lookup, "DATAGROUND_OPENSHELL_EXPORT_WORKSPACE"); err != nil {
		return workerConfig{}, err
	}
	if err := requireDisjointAbsoluteWorkspaces(config.policyWorkspace, config.exportWorkspace); err != nil {
		return workerConfig{}, err
	}
	if config.s3Endpoint, err = requiredEnvironment(lookup, "DATAGROUND_S3_ENDPOINT"); err != nil {
		return workerConfig{}, err
	}
	if err := requireLoopbackHTTPOrigin(config.s3Endpoint); err != nil {
		return workerConfig{}, fmt.Errorf("DATAGROUND_S3_ENDPOINT: %w", err)
	}
	if config.s3Bucket, err = requiredEnvironment(lookup, "DATAGROUND_S3_BUCKET"); err != nil {
		return workerConfig{}, err
	}
	requestTimeout, err := requiredEnvironment(lookup, "DATAGROUND_S3_REQUEST_TIMEOUT")
	if err != nil {
		return workerConfig{}, err
	}
	config.s3RequestTimeout, err = time.ParseDuration(requestTimeout)
	if err != nil || config.s3RequestTimeout < time.Second || config.s3RequestTimeout > 10*time.Minute {
		return workerConfig{}, errors.New("DATAGROUND_S3_REQUEST_TIMEOUT must be between 1s and 10m")
	}
	maximumBytes, err := requiredEnvironment(lookup, "DATAGROUND_INVOCATION_ARTIFACT_MAX_BYTES")
	if err != nil {
		return workerConfig{}, err
	}
	config.maximumArtifactBytes, err = strconv.ParseInt(maximumBytes, 10, 64)
	if err != nil || config.maximumArtifactBytes <= 0 || config.maximumArtifactBytes > maximumConfiguredArtifactBytes {
		return workerConfig{}, fmt.Errorf(
			"DATAGROUND_INVOCATION_ARTIFACT_MAX_BYTES must be between 1 and %d",
			maximumConfiguredArtifactBytes,
		)
	}
	if config.exportEnabled() && config.maximumArtifactBytes < workspace.MaximumChangeSetBytes {
		return workerConfig{}, fmt.Errorf("owned workspace export requires DATAGROUND_INVOCATION_ARTIFACT_MAX_BYTES of at least %d", workspace.MaximumChangeSetBytes)
	}
	return config, nil
}

func requiredEnvironment(lookup environmentLookup, name string) (string, error) {
	value, found := lookup(name)
	if !found || value == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	return value, nil
}

func requireLoopbackHTTPOrigin(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" || parsed.User != nil ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("a plain HTTP loopback origin without path, credentials, query, or fragment is required")
	}
	host := parsed.Hostname()
	address := net.ParseIP(host)
	if !strings.EqualFold(host, "localhost") && (address == nil || !address.IsLoopback()) {
		return errors.New("a loopback host is required")
	}
	return nil
}

func requireDisjointAbsoluteWorkspaces(policyRoot string, exportRoot string) error {
	policyRoot = filepath.Clean(policyRoot)
	exportRoot = filepath.Clean(exportRoot)
	if !filepath.IsAbs(policyRoot) || !filepath.IsAbs(exportRoot) ||
		policyRoot == string(filepath.Separator) || exportRoot == string(filepath.Separator) {
		return errors.New("OpenShell workspaces must be non-root absolute paths")
	}
	if pathContains(policyRoot, exportRoot) || pathContains(exportRoot, policyRoot) {
		return errors.New("OpenShell policy and export workspaces must be disjoint")
	}
	return nil
}

func pathContains(parent string, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func composeWorkerDriver(
	ctx context.Context,
	pool *pgxpool.Pool,
	repository *persistence.Repository,
	config workerConfig,
) (reconcile.EffectDriver, *workerResources, error) {
	if config.mode == workerModeReference {
		return reconcile.NewReferenceDriver(pool), &workerResources{}, nil
	}
	if config.mode != workerModeGovernedDevelopment || pool == nil || repository == nil {
		return nil, nil, errors.New("governed worker configuration and durable dependencies are required")
	}

	if config.waitForPublication {
		if err := awaitGovernedRevisionPublication(ctx, repository, config.runtimeTarget()); err != nil {
			return nil, nil, err
		}
	}

	resources := &workerResources{}
	fail := func(cause error) (reconcile.EffectDriver, *workerResources, error) {
		return nil, nil, errors.Join(cause, resources.Close())
	}
	var checker runtimeCertificationReadiness
	var candidateImage, model, acceptanceProfile string
	var err error
	if config.localAcceptance != nil {
		if !config.localAcceptance.valid() {
			return nil, nil, ErrRuntimeCertificationUnavailable
		}
		resources.runtimeAcceptance = &localRuntimeAcceptanceChecker{config: *config.localAcceptance}
		checker = resources.runtimeAcceptance
		acceptanceProfile = config.localAcceptance.acceptanceProfile()
		candidateImage, model = config.localAcceptance.image, config.localAcceptance.model
	} else {
		checker, err = newRuntimeCertificationChecker(config.certification, nodeRuntimeCertificationVerifier{})
		if err != nil {
			return nil, nil, err
		}
	}
	if err := checker.Check(ctx); err != nil {
		return fail(err)
	}
	var runtimeProfile string
	if err := pool.QueryRow(ctx, `
		SELECT runtime_profile
		FROM service_revisions
		WHERE isolation_domain_id = $1
		  AND service_id = $2
		  AND id = $3
		  AND state = 'published'
	`, config.runtimeTarget().isolationDomainID, config.runtimeTarget().serviceID,
		config.runtimeTarget().revisionID).Scan(&runtimeProfile); err != nil ||
		runtimeProfile != reconcile.CodexAppServerRuntimeProfileV1 {
		return fail(ErrRuntimeCertificationScopeMismatch)
	}
	resources.readiness = checker
	resources.interactionExpiry, err = newInteractionExpiryOwner(ctx, repository, config.isolationDomainID, interactionExpiryInterval, interactionExpiryTimeout)
	if err != nil {
		return fail(err)
	}
	readiness := governedWorkerReadiness{certification: checker, interactions: resources.interactionExpiry}
	resources.readiness = readiness
	policyWorkspace, err := openshell.OpenPolicyWorkspace(config.policyWorkspace)
	if err != nil {
		return fail(err)
	}
	resources.policyWorkspace = policyWorkspace
	exportWorkspace, err := openshell.OpenExportWorkspace(config.exportWorkspace, config.maximumArtifactBytes)
	if err != nil {
		return fail(err)
	}
	resources.exportWorkspace = exportWorkspace

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	objectStore, err := s3store.New(s3store.Config{
		Endpoint:             config.s3Endpoint,
		Bucket:               config.s3Bucket,
		AddressingStyle:      s3store.PathStyle,
		AllowHTTPForLoopback: true,
		HTTPClient: &http.Client{
			Transport: transport,
			Timeout:   config.s3RequestTimeout,
		},
	})
	if err != nil {
		return fail(err)
	}
	artifactStore, err := s3store.NewArtifactStore(objectStore, config.maximumArtifactBytes)
	if err != nil {
		return fail(err)
	}
	artifactFinalizer, err := artifact.NewFinalizer(
		repository,
		artifactStore,
		artifactStore,
		artifact.FinalizerConfig{MaximumBytes: config.maximumArtifactBytes},
	)
	if err != nil {
		return fail(err)
	}

	executionStore := executionpostgres.New(pool)
	providerProfiles, err := execution.NewProviderProfileRegistry([]string{governedProviderProfile})
	if err != nil {
		return fail(err)
	}
	openShellProvider := openshell.New(openshell.Config{
		Binary:           config.openShellBinary,
		ExpectedVersion:  governedOpenShellVersion,
		PolicyWorkspace:  policyWorkspace,
		ExportWorkspace:  exportWorkspace,
		StateStore:       executionStore,
		ProviderProfiles: providerProfiles,
	}, openshell.ExecRunner{})
	if err := openShellProvider.Check(ctx); err != nil {
		return fail(err)
	}
	provider := &certifiedExecutionProvider{
		ExecutionProvider: openShellProvider,
		readiness:         readiness,
		target:            config.runtimeTarget(),
		workspaceExport:   config.exportEnabled(),
	}

	bundles, err := execution.NewObjectEnforcementBundleSource(executionStore, objectStore)
	if err != nil {
		return fail(err)
	}
	plans := governedExecutionPlanStore{
		ExecutionPlanStore: executionStore, candidateImage: candidateImage,
		acceptanceProfile: acceptanceProfile, readiness: readiness, target: config.runtimeTarget(),
		workspacePlanDigest: config.workspacePlanDigest,
	}
	var preparer *reconcile.InvocationWorkspacePreparer
	var completion *reconcile.InvocationWorkspaceCompletion
	var admission *execution.Admission
	if config.sourceEnabled() {
		sourceStore, sourceErr := s3store.NewWorkspaceSourceStore(objectStore)
		if sourceErr != nil {
			return fail(sourceErr)
		}
		sourcePlan, sourceErr := plans.GetExecutionPlan(ctx, config.isolationDomainID, config.runtimeTarget().revisionID)
		if sourceErr != nil {
			return fail(sourceErr)
		}
		preparer, err = config.workspacePreparer(repository, sourceStore, sourcePlan)
		if err != nil {
			return fail(err)
		}
		if config.exportEnabled() {
			completion, err = config.workspaceCompletion(repository, sourceStore, artifactStore, sourcePlan)
			if err != nil {
				return fail(err)
			}
		}
		admission, err = execution.NewWorkspaceCredentialMediatedAdmission(plans, bundles, provider, durableProviderCredentialAuthorizer{repository: repository}, sourcePlan)
	} else {
		admission, err = execution.NewCredentialMediatedAdmission(plans, bundles, provider, durableProviderCredentialAuthorizer{repository: repository})
	}
	if err != nil {
		return fail(err)
	}
	policySource, err := reconcile.NewDurableInvocationAuthorizationPolicySource(repository)
	if err != nil {
		return fail(err)
	}
	activePolicy, err := policySource.ResolveInvocationAuthorizationPolicy(
		ctx,
		reconcile.InvocationAuthorizationPolicyScope{
			IsolationDomainID: config.runtimeTarget().isolationDomainID,
			ServiceID:         config.runtimeTarget().serviceID,
			RevisionID:        config.runtimeTarget().revisionID,
		},
	)
	if err != nil {
		return fail(err)
	}
	if !config.acceptsInvocationPolicy(activePolicy.Contract) {
		return fail(errors.New("approval-capable invocation authorization policy is required"))
	}
	baseAuthorizer, err := reconcile.NewAuditedCedarInvocationAuthorizer(policySource, repository)
	if err != nil {
		return fail(err)
	}
	authorizer := &certifiedInvocationAuthorizer{
		delegate: baseAuthorizer, readiness: readiness, target: config.runtimeTarget(),
	}
	admissionDriver, err := reconcile.NewInvocationAdmissionDriver(
		repository,
		authorizer,
		admission,
		executionStore,
	)
	if err != nil {
		return fail(err)
	}
	runtimeDriver, err := reconcile.NewInvocationRuntimeDriver(
		repository,
		authorizer,
		governedCodexRuntimeRequestBuilder{model: model, workspaceSource: config.sourceEnabled()},
		executionStore,
		provider,
		governedCodexRuntimeAdapterFactory{},
		artifactFinalizer,
		reconcile.InvocationRuntimeDriverConfig{
			WorkspaceCompletion: completion,
			WorkspacePreparer:   preparer,
			LeaseDuration:       governedRuntimeLeaseDuration,
			RenewInterval:       governedRuntimeRenewInterval,
			Readiness:           readiness.Check,
			ApprovalStore:       repository,
			ApprovalAuthorizer:  authorizer,
		},
	)
	if err != nil {
		return fail(err)
	}
	cancellationDriver, err := reconcile.NewInvocationCancellationDriver(
		repository,
		authorizer,
		executionStore,
		provider,
	)
	if err != nil {
		return fail(err)
	}
	if completion != nil {
		cancellationDriver, err = reconcile.NewOwnedInvocationCancellationDriver(repository, authorizer, executionStore, provider, completion, readiness.Check)
		if err != nil {
			return fail(err)
		}
	}
	routed, err := reconcile.NewGovernedInvocationDriver(
		reconcile.NewReferenceDriver(pool),
		admissionDriver,
		runtimeDriver,
		cancellationDriver,
	)
	if err != nil {
		return fail(err)
	}
	driver := &certificationBoundDriver{
		delegate: routed, readiness: readiness, target: config.runtimeTarget(),
	}
	if err := readiness.Check(ctx); err != nil {
		return fail(err)
	}
	if _, err := openShellProvider.RegisterGateway(ctx, execution.GatewayRegistration{
		IsolationDomainID: config.isolationDomainID,
		ID:                config.gatewayID,
		Endpoint:          config.gatewayEndpoint,
		Driver:            governedGatewayDriver,
		Capabilities:      []string{reconcile.CodexAppServerRuntimeProfileV1},
	}); err != nil {
		return fail(err)
	}
	return driver, resources, nil
}
