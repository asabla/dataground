package canarylauncher

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/execution/openshell"
	"github.com/asabla/dataground/internal/security/canaryprofile"
)

// QualificationResult records a completed release-specific synthetic run. Construction
// requires the launcher to have confirmed teardown of the whole topology.
type QualificationResult struct {
	profile    canaryprofile.QualificationProfile
	collection json.RawMessage
}

// CandidateScan is a completed synthetic observation of one local image.
// Only the publication verifier can bind it to a signed repository digest.
type CandidateScan struct {
	result QualificationResult
	image  string
}

func (scan CandidateScan) ImageID() string { return scan.image }

func (scan CandidateScan) MarshalJSON() ([]byte, error) {
	if !candidateImagePattern.MatchString(scan.image) {
		return nil, ErrLaunch
	}
	return scan.result.MarshalJSON()
}

func ScanCandidate(ctx context.Context, config Config, tools, image string) (CandidateScan, error) {
	if ctx == nil || runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || tools == "" ||
		!candidateImagePattern.MatchString(image) || config.supervisorCandidateImage != "" || config.qualification != nil {
		return CandidateScan{}, ErrInvalidConfiguration
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := inspectCandidate(ctx, config, image); err != nil {
		return CandidateScan{}, err
	}
	profile, _ := canaryprofile.Qualification(canaryprofile.Release0114)
	profile.ReportVersion = "dataground.dev.openshell-0114-local-scan/v1"
	config.qualification, config.qualificationTools = &profile, tools
	result, err := run(ctx, config, image)
	if err != nil {
		return CandidateScan{}, err
	}
	collection, err := result.CandidateCollection()
	if err != nil {
		return CandidateScan{}, err
	}
	return CandidateScan{result: QualificationResult{profile: profile, collection: collection}, image: image}, nil
}

func RunQualification(ctx context.Context, config Config, version, tools string) (QualificationResult, error) {
	profile, ok := canaryprofile.Qualification(version)
	if !ok || (profile.Tools != nil) != (tools != "") || config.supervisorCandidateImage != "" || config.qualification != nil {
		return QualificationResult{}, ErrInvalidConfiguration
	}
	config.qualification = &profile
	config.qualificationTools = tools
	result, err := run(ctx, config, "")
	if err != nil {
		return QualificationResult{}, err
	}
	collection, err := result.QualificationCollection()
	if err != nil {
		return QualificationResult{}, err
	}
	return QualificationResult{profile: profile, collection: collection}, nil
}

func (result QualificationResult) MarshalJSON() ([]byte, error) {
	if len(result.collection) == 0 {
		return nil, ErrLaunch
	}
	return json.Marshal(struct {
		Tools               *canaryprofile.QualificationTools `json:"tools,omitempty"`
		SchemaVersion       string                            `json:"schemaVersion"`
		OpenShellVersion    string                            `json:"openShellVersion"`
		CredentialSource    string                            `json:"credentialSource"`
		CandidateSHA256     string                            `json:"candidateSHA256"`
		SandboxRuntimeImage string                            `json:"sandboxRuntimeImage"`
		PolicySHA256        string                            `json:"policySHA256"`
		GatewayCleanup      string                            `json:"gatewayCleanup"`
		Collection          json.RawMessage                   `json:"collection"`
	}{
		Tools:               result.profile.Tools,
		SchemaVersion:       result.profile.ReportVersion,
		OpenShellVersion:    result.profile.Version,
		CredentialSource:    "synthetic-only",
		CandidateSHA256:     result.profile.ManifestSHA,
		SandboxRuntimeImage: result.profile.RuntimeImage,
		PolicySHA256:        canaryprofile.QualificationPolicySHA,
		GatewayCleanup:      "removed",
		Collection:          result.collection,
	})
}

func verifyQualificationArchive(root string, profile canaryprofile.QualificationProfile) error {
	content, err := readVerifiedFile(filepath.Join(root, profile.Manifest()), profile.ManifestSHA)
	if err != nil {
		return err
	}
	var manifest struct {
		Inputs map[string]struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
		} `json:"inputs"`
	}
	expected := 6
	if profile.Tools != nil {
		expected++
	}
	if err := json.Unmarshal(content, &manifest); err != nil || len(manifest.Inputs) != expected {
		return ErrTopologyDrift
	}
	for _, file := range manifest.Inputs {
		if _, err := readVerifiedFile(filepath.Join(root, file.Path), file.SHA256); err != nil {
			return err
		}
	}
	return nil
}

func qualificationPortsAvailable() bool {
	gateway, err := net.Listen("tcp4", "127.0.0.1:8080")
	if err != nil {
		return false
	}
	defer gateway.Close()
	health, err := net.Listen("tcp4", "127.0.0.1:8081")
	if err != nil {
		return false
	}
	return health.Close() == nil
}

func importQualificationProvider(ctx context.Context, config resolvedConfig, topology *topologyWorkspace, runner openshell.ExecRunner, profile canaryprofile.QualificationProfile) error {
	contents, err := readVerifiedFile(filepath.Join(config.repositoryRoot, profile.Archive(), "local/providers/dataground-codex-chatgpt.yaml"),
		profile.ProviderProfileSHA256)
	if err != nil {
		return err
	}
	path := filepath.Join(topology.StatePath(), "qualification-provider.yaml")
	if _, err := writeTopologyFile(path, contents); err != nil {
		return err
	}
	result, err := runner.Run(ctx, config.openShellBinary,
		"--gateway-endpoint", canaryprofile.GatewayEndpoint, "--workspace", "default",
		"provider", "profile", "import", "--file", path)
	defer clear(result.Stdout)
	if err != nil || result.ExitCode != 0 {
		return ErrLaunch
	}
	return nil
}

type qualificationProvisioner struct {
	provider *openshell.Provider
}

func (provisioner qualificationProvisioner) CreateCredentialEvidenceProvider(
	ctx context.Context,
	request execution.CredentialEvidenceProviderRequest,
) (execution.ProviderBinding, error) {
	return provisioner.provider.CreateQualificationCredentialProvider(ctx, request)
}

// Freeze the exact bytes before launching anything. Only libexec is mounted
// into the stock gateway. The CLI stays private to the launcher.
func (workspace *topologyWorkspace) installQualificationTools(cli, source string, pins canaryprofile.QualificationTools) (string, error) {
	source, err := filepath.Abs(source)
	if err != nil {
		return "", ErrInvalidConfiguration
	}
	tools := filepath.Join(workspace.path, "tools")
	if err := os.Mkdir(tools, 0o700); err != nil {
		return "", ErrLaunch
	}
	workspace.toolsInfo, err = os.Lstat(tools)
	if err != nil || !workspace.toolsInfo.IsDir() {
		return "", ErrLaunch
	}
	libexec := filepath.Join(tools, "libexec")
	if err := os.Mkdir(libexec, 0o700); err != nil {
		return "", ErrLaunch
	}
	privateCLI := filepath.Join(tools, "openshell")
	for _, tool := range []struct{ source, destination, digest string }{
		{cli, privateCLI, pins.CLI},
		{filepath.Join(source, "openshell-driver-docker"), filepath.Join(libexec, "openshell-driver-docker"), pins.DockerDriver},
		{filepath.Join(source, "openshell-sandbox"), filepath.Join(libexec, "openshell-sandbox"), pins.SandboxRuntime},
	} {
		content, err := readVerifiedBytes(tool.source, tool.digest, 64<<20)
		if err != nil {
			return "", err
		}
		if _, err := writeTopologyFile(tool.destination, content); err != nil {
			return "", ErrLaunch
		}
		if err := os.Chmod(tool.destination, 0o500); err != nil {
			return "", ErrLaunch
		}
	}
	return privateCLI, nil
}
