package canarylauncher

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"

	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/execution/openshell"
	"github.com/asabla/dataground/internal/security/canaryprofile"
)

// QualificationResult records a completed 0.1.12 synthetic run. Construction
// requires the launcher to have confirmed teardown of the whole topology.
type QualificationResult struct {
	collection json.RawMessage
}

func RunQualification(ctx context.Context, config Config) (QualificationResult, error) {
	if config.supervisorCandidateImage != "" || config.qualification {
		return QualificationResult{}, ErrInvalidConfiguration
	}
	config.qualification = true
	result, err := run(ctx, config, "")
	if err != nil {
		return QualificationResult{}, err
	}
	collection, err := result.QualificationCollection()
	if err != nil {
		return QualificationResult{}, err
	}
	return QualificationResult{collection: collection}, nil
}

func (result QualificationResult) MarshalJSON() ([]byte, error) {
	if len(result.collection) == 0 {
		return nil, ErrLaunch
	}
	return json.Marshal(struct {
		SchemaVersion       string          `json:"schemaVersion"`
		OpenShellVersion    string          `json:"openShellVersion"`
		CredentialSource    string          `json:"credentialSource"`
		CandidateSHA256     string          `json:"candidateSHA256"`
		SandboxRuntimeImage string          `json:"sandboxRuntimeImage"`
		PolicySHA256        string          `json:"policySHA256"`
		GatewayCleanup      string          `json:"gatewayCleanup"`
		Collection          json.RawMessage `json:"collection"`
	}{
		SchemaVersion:       canaryprofile.QualificationReportVersion,
		OpenShellVersion:    canaryprofile.QualificationVersion,
		CredentialSource:    "synthetic-only",
		CandidateSHA256:     canaryprofile.QualificationManifestSHA,
		SandboxRuntimeImage: canaryprofile.QualificationRuntimeImage,
		PolicySHA256:        canaryprofile.QualificationPolicySHA,
		GatewayCleanup:      "removed",
		Collection:          result.collection,
	})
}

func verifyQualificationArchive(root string) error {
	content, err := readVerifiedFile(filepath.Join(root, canaryprofile.QualificationManifest), canaryprofile.QualificationManifestSHA)
	if err != nil {
		return err
	}
	var manifest struct {
		Inputs map[string]struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
		} `json:"inputs"`
	}
	if err := json.Unmarshal(content, &manifest); err != nil || len(manifest.Inputs) != 6 {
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

func importQualificationProvider(ctx context.Context, config resolvedConfig, topology *topologyWorkspace, runner openshell.ExecRunner) error {
	contents, err := readVerifiedFile(filepath.Join(config.repositoryRoot, canaryprofile.QualificationProviderPath),
		canaryprofile.Qualification().ProviderProfileSHA256)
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
