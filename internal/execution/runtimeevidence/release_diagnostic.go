package runtimeevidence

import (
	"context"
	"path/filepath"

	"github.com/asabla/dataground/internal/security/canarylauncher"
	"github.com/asabla/dataground/internal/security/canaryprofile"
)

const releaseProfileSHA256 = "9659f8254d824edb3b08c212b8b8b47b4ee4995b148c66a0f5a957bfdb924145"

type ReleaseDiagnosticConfig struct {
	Launcher            canarylauncher.Config
	Tools               string
	SourceCommit        string
	CredentialDirectory string
	Model               string
	Scan                canarylauncher.CandidateScan
	ScanSHA256          string
}

type releaseBinding struct {
	gateway  string
	rendered string
	scan     string
}

// LaunchReleaseDiagnostic requires an in-process completed scan. No file,
// digest or historical diagnostic alone can select the model-backed path.
func LaunchReleaseDiagnostic(ctx context.Context, config ReleaseDiagnosticConfig) (LocalDiagnosticResult, error) {
	if ctx == nil || ctx.Err() != nil || !commitmentPattern.MatchString(config.Scan.ImageID()) ||
		!commitmentPattern.MatchString("sha256:"+config.ScanSHA256) || !commitPattern.MatchString(config.SourceCommit) ||
		!filepath.IsAbs(config.CredentialDirectory) || !diagnosticModelPattern.MatchString(config.Model) {
		return LocalDiagnosticResult{}, ErrLauncherConfiguration
	}
	return runReleaseDiagnostic(ctx, config, config.Scan.ImageID(), defaultLauncherDependencies())
}

func runReleaseDiagnostic(ctx context.Context, config ReleaseDiagnosticConfig, image string, deps launcherDependencies) (result LocalDiagnosticResult, outcome error) {
	runCtx, cancel := context.WithTimeout(ctx, localDiagnosticTimeout)
	defer cancel()
	runID, err := newRuntimeLauncherRunID()
	if err != nil {
		return LocalDiagnosticResult{}, err
	}
	gateway, err := canarylauncher.OpenReleaseGateway(config.Launcher, config.Tools, runID)
	if err != nil {
		return LocalDiagnosticResult{}, ErrLauncherConfiguration
	}
	// Own the frozen CLI even on a preflight failure before launch adopts the gateway.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), runtimeLauncherCleanupTimeout)
		defer cancel()
		if gateway.Cleanup(cleanup) != nil {
			result = LocalDiagnosticResult{}
			outcome = ErrLauncherCleanup
		}
	}()
	deps.newRunID = func() (string, error) { return runID, nil }
	deps.openTopology = func(DockerTopologyConfig) (launcherTopology, error) { return gateway, nil }
	deps.openPorts = func(binary, id string, workspace launcherWorkspace) (launcherPorts, error) {
		return runtimeLauncherPortsForVersion(binary, id, workspace, canaryprofile.Release0114)
	}
	deps.checkCandidate = func(_ context.Context, selection LauncherConfig) error {
		if selection.candidateImage != image || selection.policyProfile != RosettaRuntimePolicyProfile {
			return ErrLauncherConfiguration
		}
		return nil
	}
	value, err := launch(runCtx, LauncherConfig{
		release0114: true, workspaceSource: true, workspaceExport: true,
		RepositoryRoot: config.Launcher.RepositoryRoot, WorkspaceRoot: config.Launcher.WorkspaceRoot,
		OpenShellBinary: gateway.Binary(), CredentialDirectory: config.CredentialDirectory,
		Provenance:      Provenance{SourceCommit: config.SourceCommit},
		diagnosticModel: config.Model, candidateImage: image, policyProfile: RosettaRuntimePolicyProfile,
	}, deps)
	if err != nil {
		return LocalDiagnosticResult{}, err
	}
	if !value.complete || value.record.Run.ID != runID || value.record.Run.Provenance.SourceCommit != config.SourceCommit || value.candidateImage != image || value.diagnosticModel != config.Model {
		return LocalDiagnosticResult{}, ErrLauncherRun
	}
	return LocalDiagnosticResult{result: value, release: &releaseBinding{gateway: gateway.Name(), rendered: gateway.RenderedSHA256(), scan: config.ScanSHA256}}, nil
}

func (binding *releaseBinding) bind(record *localDiagnosticRecord) error {
	if record.SchemaVersion != ownedWorkspaceDiagnosticSchema || record.PolicySource == nil ||
		record.SupervisorCandidate != nil || record.CandidateCredentialCheck != "passed" ||
		binding.gateway != "dg-canary-gateway-"+record.Run.ID ||
		!commitmentPattern.MatchString("sha256:"+binding.scan) || !commitmentPattern.MatchString("sha256:"+binding.rendered) {
		return ErrRunIncomplete
	}
	release, _ := canaryprofile.Qualification(canaryprofile.Release0114)
	record.SchemaVersion = "dataground.dev.openshell-runtime-diagnostic/v9"
	record.ProfileSHA256 = releaseProfileSHA256
	record.CredentialScanSHA256 = binding.scan
	record.GatewayCleanup = "removed"
	// The execution store uses a logical gateway ID. Record the identity
	// rendered into the actual run-owned gateway config in the diagnostic.
	record.Run.Resources.Gateway = binding.gateway
	record.Profile = profile{
		OpenShellCommit: release.OpenShellCommit, GatewayImage: release.GatewayImage, SupervisorImage: release.SupervisorImage,
		SandboxImage: record.Profile.SandboxImage, RuntimeVersion: release.RuntimeVersion,
		RuntimeSchemaCanonicalSHA256: runtimeSchemaCanonicalSHA256,
		GatewayEndpoint:              release.GatewayEndpoint, Driver: release.Driver, ComposeSHA256: release.ComposeSHA256,
		GatewayConfigSHA256: release.GatewayConfigSHA256, RuntimePolicySHA256: record.Profile.RuntimePolicySHA256,
		ProviderProfileSourceSHA256: release.ProviderProfileSHA256, RenderedGatewaySHA256: binding.rendered,
	}
	return nil
}
