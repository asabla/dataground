package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ownedWorkspaceRuntimeProfile = "openshell-codex-workspace-export-candidate-development/v1"
	workspaceLocalRuntimeProfile = "openshell-codex-workspace-candidate-development/v1"
	strictLocalRuntimeProfile    = "openshell-codex-strict-candidate-development/v1"
	strictLocalEnforcementDigest = "sha256:a1d56c0470c3264c4c37183352d783ebb67911d92ef2eb6ec5f7c76c61f69f39"
	localRuntimeProfile          = "openshell-codex-candidate-development/v1"
	localRuntimeVerifier         = "scripts/local-runtime-acceptance.mjs"
	localEnforcementDigest       = "sha256:d7f510e5332068cea5106de5351973dc60f15e22e970fa9352a75d3bbd32b95d"
	maximumAcceptanceOutput      = 16 << 10
)

var (
	localAcceptanceIDPattern   = regexp.MustCompile(`^rtlocal_[0-9a-z]{20,32}$`)
	localCandidateImagePattern = regexp.MustCompile(`^ghcr\.io/asabla/dataground-codex-candidate@sha256:[a-f0-9]{64}$`)
	localModelPattern          = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

type localRuntimeAcceptanceConfig struct {
	profile           governedProfile
	strict            *strictLocalRuntimeConfig
	target            runtimeCertificationTarget
	envelopeFile      string
	trustFile         string
	evidenceDirectory string
	envelopeSHA256    string
	trustSHA256       string
	sourceRevision    string
	minimumGeneration uint64
	rejectedIDs       []string
	image             string
	model             string
	nodeBinary        string
	githubBinary      string
}

func loadProfileAcceptance(lookup environmentLookup, profile governedProfile) (*localRuntimeAcceptanceConfig, error) {
	config := &localRuntimeAcceptanceConfig{profile: profile}
	for _, input := range []struct {
		name        string
		destination *string
	}{
		{"DATAGROUND_DEVELOPMENT_ISOLATION_DOMAIN_ID", &config.target.isolationDomainID},
		{"DATAGROUND_LOCAL_RUNTIME_SERVICE_ID", &config.target.serviceID},
		{"DATAGROUND_LOCAL_RUNTIME_REVISION_ID", &config.target.revisionID},
		{"DATAGROUND_LOCAL_RUNTIME_ENVELOPE", &config.envelopeFile},
		{"DATAGROUND_LOCAL_RUNTIME_TRUST", &config.trustFile},
		{"DATAGROUND_LOCAL_RUNTIME_EVIDENCE_DIRECTORY", &config.evidenceDirectory},
		{"DATAGROUND_LOCAL_RUNTIME_ENVELOPE_SHA256", &config.envelopeSHA256},
		{"DATAGROUND_LOCAL_RUNTIME_TRUST_SHA256", &config.trustSHA256},
		{"DATAGROUND_LOCAL_RUNTIME_SOURCE_REVISION", &config.sourceRevision},
		{"DATAGROUND_LOCAL_RUNTIME_IMAGE", &config.image},
		{"DATAGROUND_LOCAL_RUNTIME_MODEL", &config.model},
		{"DATAGROUND_LOCAL_RUNTIME_NODE_BINARY", &config.nodeBinary},
		{"DATAGROUND_LOCAL_RUNTIME_GITHUB_BINARY", &config.githubBinary},
	} {
		var err error
		*input.destination, err = requiredEnvironment(lookup, input.name)
		if err != nil {
			return nil, err
		}
	}
	minimum, err := requiredEnvironment(lookup, "DATAGROUND_LOCAL_RUNTIME_MINIMUM_GENERATION")
	if err != nil {
		return nil, err
	}
	config.minimumGeneration, err = strconv.ParseUint(minimum, 10, 64)
	if err != nil {
		return nil, ErrRuntimeCertificationUnavailable
	}
	if rejected, found := lookup("DATAGROUND_LOCAL_RUNTIME_REJECTED_IDS"); found {
		config.rejectedIDs = strings.Split(rejected, ",")
		slices.Sort(config.rejectedIDs)
		config.rejectedIDs = slices.Compact(config.rejectedIDs)
	}
	if profile.requiresStrictTopology() {
		config.strict, err = loadStrictLocalRuntimeConfig(lookup)
		if err != nil {
			return nil, err
		}
	}
	if !config.valid() {
		return nil, ErrRuntimeCertificationUnavailable
	}
	return config, nil
}

func cleanAbsoluteAcceptancePath(value string) bool {
	return filepath.IsAbs(value) && filepath.Clean(value) == value && value != string(filepath.Separator) && !strings.ContainsRune(value, 0)
}

func (config localRuntimeAcceptanceConfig) valid() bool {
	if config.profile.openShellVersion() == "" || config.profile == governedCertificationProfile ||
		config.profile.requiresStrictTopology() != (config.strict != nil) || (config.strict != nil && !config.strict.valid()) {
		return false
	}
	if !config.target.valid() || !sha256Pattern.MatchString(config.envelopeSHA256) ||
		!sha256Pattern.MatchString(config.trustSHA256) || !commitPattern.MatchString(config.sourceRevision) ||
		config.minimumGeneration == 0 || config.minimumGeneration > maximumSafeJSONInteger ||
		!localCandidateImagePattern.MatchString(config.image) || !localModelPattern.MatchString(config.model) ||
		config.envelopeFile == config.trustFile || filepath.Base(config.githubBinary) != "gh" ||
		strings.ContainsRune(config.githubBinary, os.PathListSeparator) {
		return false
	}
	for _, path := range []string{config.envelopeFile, config.trustFile, config.evidenceDirectory, config.nodeBinary, config.githubBinary} {
		if !cleanAbsoluteAcceptancePath(path) {
			return false
		}
	}
	for _, id := range config.rejectedIDs {
		if !localAcceptanceIDPattern.MatchString(id) {
			return false
		}
	}
	return true
}

func (config workerConfig) runtimeTarget() runtimeCertificationTarget {
	if config.localAcceptance != nil {
		return config.localAcceptance.target
	}
	return config.certification.target
}

type localAcceptanceCommand func(context.Context, string, []string, []string) ([]byte, error)

type localRuntimeAcceptanceChecker struct {
	config           localRuntimeAcceptanceConfig
	run              localAcceptanceCommand
	mu               sync.Mutex
	closed           bool
	deploymentFailed bool
	observation      runtimeDeploymentObservation
	observe          runtimeDeploymentObserverFactory
}

type acceptanceOutput struct{ buffer bytes.Buffer }

func (output *acceptanceOutput) Write(value []byte) (int, error) {
	if output.buffer.Len()+len(value) > maximumAcceptanceOutput {
		return 0, ErrRuntimeCertificationUnavailable
	}
	return output.buffer.Write(value)
}

func executeLocalAcceptance(ctx context.Context, binary string, arguments []string, environment []string) ([]byte, error) {
	command := exec.CommandContext(ctx, binary, arguments...)
	command.Env = environment
	command.Stderr = io.Discard
	command.WaitDelay = time.Second
	var output acceptanceOutput
	command.Stdout = &output
	if err := command.Run(); err != nil {
		return nil, ErrRuntimeCertificationUnavailable
	}
	return output.buffer.Bytes(), nil
}

type localRuntimeAcceptanceProof struct {
	acceptanceID string
	generation   uint64
	expiresAt    time.Time
}

func (checker *localRuntimeAcceptanceChecker) Check(ctx context.Context) error {
	_, err := checker.check(ctx)
	return err
}

func (checker *localRuntimeAcceptanceChecker) unavailable() bool {
	checker.mu.Lock()
	defer checker.mu.Unlock()
	return checker.closed || checker.deploymentFailed
}

func (checker *localRuntimeAcceptanceChecker) check(ctx context.Context) (localRuntimeAcceptanceProof, error) {
	if checker == nil || ctx == nil || ctx.Err() != nil || !checker.config.valid() || checker.unavailable() {
		return localRuntimeAcceptanceProof{}, ErrRuntimeCertificationUnavailable
	}
	config := checker.config
	arguments := []string{
		localRuntimeVerifier, "verify", config.envelopeFile, config.trustFile, config.evidenceDirectory,
		config.trustSHA256, config.sourceRevision, config.envelopeSHA256, config.target.isolationDomainID,
		config.target.serviceID, config.target.revisionID, strconv.FormatUint(config.minimumGeneration, 10),
	}
	if len(config.rejectedIDs) > 0 {
		arguments = append(arguments, strings.Join(config.rejectedIDs, ","))
	}
	// Only the deployment-selected gh directory is added to the child's search
	// path. Model, registry, database and ambient account credentials stay out.
	environment := []string{"PATH=" + filepath.Dir(config.githubBinary) + string(os.PathListSeparator) + "/usr/bin:/bin"}
	run := checker.run
	if run == nil {
		run = executeLocalAcceptance
	}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	output, err := run(ctx, config.nodeBinary, arguments, environment)
	if err != nil || len(output) == 0 || len(output) > maximumAcceptanceOutput || ctx.Err() != nil {
		return localRuntimeAcceptanceProof{}, ErrRuntimeCertificationUnavailable
	}
	proof, err := config.verifyReceipt(output, time.Now())
	if err != nil {
		return localRuntimeAcceptanceProof{}, err
	}
	if config.strict != nil && checker.checkDeployment(ctx) != nil {
		return localRuntimeAcceptanceProof{}, ErrRuntimeCertificationUnavailable
	}
	if checker.unavailable() || ctx.Err() != nil || !time.Now().Before(proof.expiresAt) {
		return localRuntimeAcceptanceProof{}, ErrRuntimeCertificationUnavailable
	}
	return proof, nil
}
