package runtimeevidence

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/asabla/dataground/internal/execution/openshell"
)

const localDiagnosticTimeout = 10 * time.Minute

const LocalDiagnosticSchemaVersion = "dataground.dev.openshell-runtime-diagnostic/v1"
const CandidateDiagnosticSchemaVersion = "dataground.dev.openshell-runtime-diagnostic/v3"

var diagnosticModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// LocalDiagnosticConfig deliberately has no workflow identity or acceptance
// fields. A local run cannot produce the CI evidence used for certification.
type LocalDiagnosticConfig struct {
	Questions                bool
	WorkspaceExport          bool
	WorkspaceSource          bool
	SupervisorCandidateImage string
	RepositoryRoot           string
	WorkspaceRoot            string
	CredentialDirectory      string
	OpenShellBinary          string
	DockerBinary             string
	SourceCommit             string
	Model                    string
	CandidateImage           string
	PolicyProfile            string
}

type LocalDiagnosticResult struct {
	result  Result
	release *releaseBinding
}

// LaunchLocalDiagnostic exercises the same live cases and cleanup gates with
// local provenance and an explicit model. It returns no certifiable evidence.
func LaunchLocalDiagnostic(ctx context.Context, config LocalDiagnosticConfig) (LocalDiagnosticResult, error) {
	return launchLocalDiagnostic(ctx, config, defaultLauncherDependencies())
}

func launchLocalDiagnostic(ctx context.Context, config LocalDiagnosticConfig, dependencies launcherDependencies) (LocalDiagnosticResult, error) {
	if ctx == nil || !diagnosticModelPattern.MatchString(config.Model) || !validSupervisorSelection(config.SupervisorCandidateImage, config.PolicyProfile, config.CandidateImage, config.Model) {
		return LocalDiagnosticResult{}, ErrLauncherConfiguration
	}
	runCtx, cancel := context.WithTimeout(ctx, localDiagnosticTimeout)
	defer cancel()
	result, err := launch(runCtx, LauncherConfig{
		questions:       config.Questions,
		workspaceSource: config.WorkspaceSource,
		workspaceExport: config.WorkspaceExport,
		RepositoryRoot:  config.RepositoryRoot, WorkspaceRoot: config.WorkspaceRoot,
		CredentialDirectory: config.CredentialDirectory, OpenShellBinary: config.OpenShellBinary,
		DockerBinary: config.DockerBinary, Provenance: Provenance{SourceCommit: config.SourceCommit},
		diagnosticModel:          config.Model,
		candidateImage:           config.CandidateImage,
		policyProfile:            config.PolicyProfile,
		supervisorCandidateImage: config.SupervisorCandidateImage,
	}, dependencies)
	if err != nil {
		return LocalDiagnosticResult{}, err
	}
	if !result.complete || result.questionsRequired != config.Questions || result.workspaceExportRequired != config.WorkspaceExport || result.workspaceSourceRequired != config.WorkspaceSource || result.diagnosticModel != config.Model || result.candidateImage != config.CandidateImage || result.policyProfile != config.PolicyProfile || result.supervisorCandidateImage != config.SupervisorCandidateImage || result.record.Run.Provenance.WorkflowRunID != 0 || result.record.Run.Provenance.Workflow != "" || result.record.Run.Provenance.ArtifactName != "" {
		return LocalDiagnosticResult{}, ErrLauncherRun
	}
	return LocalDiagnosticResult{result: result}, nil
}

func validCandidateSelection(image, model string) bool {
	return image == "" || (commitmentPattern.MatchString(image) && diagnosticModelPattern.MatchString(model))
}

func validRunProvenance(provenance Provenance, diagnosticModel string) bool {
	if !commitPattern.MatchString(provenance.SourceCommit) {
		return false
	}
	if diagnosticModel != "" {
		return diagnosticModelPattern.MatchString(diagnosticModel) && provenance.WorkflowRunID == 0
	}
	return provenance.WorkflowRunID > 0 && provenance.WorkflowRunID <= maxSafeInteger
}

func (result LocalDiagnosticResult) MarshalJSON() ([]byte, error) {
	value := result.result
	if !value.complete || !diagnosticModelPattern.MatchString(value.diagnosticModel) || !validSupervisorEvidence(value.supervisorCandidateImage, value.candidateGatewaySHA256, value.policyProfile, value.candidateImage, value.diagnosticModel) || value.record.Run.Provenance.WorkflowRunID != 0 || value.record.Run.Provenance.Workflow != "" || value.record.Run.Provenance.ArtifactName != "" {
		return nil, ErrRunIncomplete
	}
	schema, credentialCheck := LocalDiagnosticSchemaVersion, ""
	expectedProfile := currentProfile()
	if value.candidateImage != "" {
		schema, credentialCheck = CandidateDiagnosticSchemaVersion, "passed"
		expectedProfile.SandboxImage = value.candidateImage
		expectedProfile.CredentialEvidenceSHA256 = ""
		expectedProfile.RuntimePolicySHA256 = diagnosticPolicyDigest(value.policyProfile)
	}
	if value.supervisorCandidateImage != "" {
		expectedProfile.SupervisorImage = value.supervisorCandidateImage
		expectedProfile.GatewayConfigSHA256 = value.candidateGatewaySHA256
	}
	if value.record.Profile != expectedProfile {
		return nil, ErrRunIncomplete
	}
	var policySource *diagnosticPolicySource
	if value.policyProfile == RosettaRuntimePolicyProfile {
		schema = rosettaDiagnosticSchemaVersion
		policySource = &diagnosticPolicySource{Profile: RosettaRuntimePolicyProfile, CompilerSourceCommit: rosettaRuntimeSourceCommit, InputSHA256: rosettaRuntimeInputSHA256}
	}
	var supervisorCandidate *diagnosticSupervisorCandidate
	if value.supervisorCandidateImage != "" {
		schema = supervisorDiagnosticSchemaVersion
		supervisorCandidate = &diagnosticSupervisorCandidate{Profile: "openshell-supervisor-candidate/v1", SourceCommit: openShellCommit, PatchSHA256: openshell.SupervisorCandidatePatchSHA256}
	}
	if value.workspaceSourceRequired {
		if (supervisorCandidate == nil && result.release == nil) || !validWorkspaceDiagnostic(value.workspaceSource, value.record.Run.ID) {
			return nil, ErrRunIncomplete
		}
		finished, _ := time.Parse(time.RFC3339Nano, value.workspaceSource.FinishedAt)
		started, err := time.Parse(time.RFC3339Nano, value.record.Run.StartedAt)
		if err != nil || finished.After(started) {
			return nil, ErrRunIncomplete
		}
		schema = workspaceDiagnosticSchemaVersion
	} else if value.workspaceSource != nil {
		return nil, ErrRunIncomplete
	}
	if value.workspaceExportRequired {
		if !value.workspaceSourceRequired || !validOwnedWorkspaceDiagnosticQuestions(value.workspaceExport, value.record.Run.ID, value.questionsRequired) {
			return nil, ErrRunIncomplete
		}
		// The export proof must fall inside the artifact case, after all model
		// sessions closed and before the sandbox teardown case.
		matched := false
		for _, check := range value.record.Checks {
			if check.Name != CheckArtifactExport {
				continue
			}
			begin, a := time.Parse(time.RFC3339Nano, check.StartedAt)
			end, b := time.Parse(time.RFC3339Nano, check.FinishedAt)
			captureStart, _ := time.Parse(time.RFC3339Nano, value.workspaceExport.StartedAt)
			captureEnd, _ := time.Parse(time.RFC3339Nano, value.workspaceExport.FinishedAt)
			matched = a == nil && b == nil && !captureStart.Before(begin) && !captureEnd.After(end)
		}
		if !matched {
			return nil, ErrRunIncomplete
		}
		schema = ownedWorkspaceDiagnosticSchema
	} else if value.workspaceExport != nil {
		return nil, ErrRunIncomplete
	}
	if value.questionsRequired {
		if !value.workspaceExportRequired || !validQuestionDiagnostic(value.questions, value.record.Run.ID) {
			return nil, ErrRunIncomplete
		}
		start, _ := time.Parse(time.RFC3339Nano, value.questions.StartedAt)
		end, _ := time.Parse(time.RFC3339Nano, value.questions.FinishedAt)
		sourceEnd, _ := time.Parse(time.RFC3339Nano, value.workspaceSource.FinishedAt)
		runStart, err := time.Parse(time.RFC3339Nano, value.record.Run.StartedAt)
		if err != nil || start.Before(sourceEnd) || end.After(runStart) {
			return nil, ErrRunIncomplete
		}
		schema = questionDiagnosticSchema
	} else if value.questions != nil {
		return nil, ErrRunIncomplete
	}

	// Use a closed local shape rather than serializing and editing CI evidence.
	record := localDiagnosticRecord{
		Questions:           value.questions,
		WorkspaceSource:     value.workspaceSource,
		WorkspaceExport:     value.workspaceExport,
		SupervisorCandidate: supervisorCandidate,
		PolicySource:        policySource, SchemaVersion: schema, Profile: value.record.Profile, CandidateCredentialCheck: credentialCheck,
		Run: localDiagnosticRun{ID: value.record.Run.ID, Resources: value.record.Run.Resources,
			StartedAt: value.record.Run.StartedAt, FinishedAt: value.record.Run.FinishedAt,
			Origin: "local", SourceCommit: value.record.Run.Provenance.SourceCommit, Model: value.diagnosticModel},
		Checks: value.record.Checks, Cleanup: value.record.Cleanup, Result: value.record.Result,
	}
	if result.release != nil {
		if err := result.release.bind(&record); err != nil {
			return nil, err
		}
	}
	return json.Marshal(record)
}

type localDiagnosticRecord struct {
	ProfileSHA256            string                         `json:"profileSHA256,omitempty"`
	CredentialScanSHA256     string                         `json:"credentialScanSHA256,omitempty"`
	GatewayCleanup           string                         `json:"gatewayCleanup,omitempty"`
	Questions                *diagnosticQuestions           `json:"questions,omitempty"`
	WorkspaceExport          *diagnosticWorkspaceExport     `json:"workspaceExport,omitempty"`
	WorkspaceSource          *diagnosticWorkspaceSource     `json:"workspaceSource,omitempty"`
	SupervisorCandidate      *diagnosticSupervisorCandidate `json:"supervisorCandidate,omitempty"`
	PolicySource             *diagnosticPolicySource        `json:"policySource,omitempty"`
	CandidateCredentialCheck string                         `json:"candidateCredentialCheck,omitempty"`
	SchemaVersion            string                         `json:"schemaVersion"`
	CertificationEligible    bool                           `json:"certificationEligible"`
	Profile                  profile                        `json:"profile"`
	Run                      localDiagnosticRun             `json:"run"`
	Checks                   []check                        `json:"checks"`
	Cleanup                  cleanup                        `json:"cleanup"`
	Result                   string                         `json:"result"`
}
type localDiagnosticRun struct {
	ID           string    `json:"id"`
	Resources    Resources `json:"resources"`
	StartedAt    string    `json:"startedAt"`
	FinishedAt   string    `json:"finishedAt"`
	Origin       string    `json:"origin"`
	SourceCommit string    `json:"sourceCommit"`
	Model        string    `json:"model"`
}

func (LocalDiagnosticConfig) MarshalJSON() ([]byte, error) { return nil, ErrSerialization }

// LocalDiagnosticError exposes only the closed launcher phase, never upstream
// output or credential-source details.
type LocalDiagnosticError struct{ stage string }

func (failure *LocalDiagnosticError) Error() string {
	return "local runtime diagnostic failed at " + failure.stage
}
func (failure *LocalDiagnosticError) Unwrap() error { return ErrLauncherRun }

// LocalDiagnosticStage preserves the launcher phase without formatting wrapped
// errors. Unconfirmed cleanup takes priority over an earlier failure.
func LocalDiagnosticStage(err error) string {
	if errors.Is(err, ErrLauncherCleanup) {
		return "cleanup"
	}
	var failure *LocalDiagnosticError
	if errors.As(err, &failure) && failure != nil && failure.stage != "" {
		return failure.stage
	}
	if errors.Is(err, ErrLauncherConfiguration) {
		return "configuration"
	}
	return "run"
}
