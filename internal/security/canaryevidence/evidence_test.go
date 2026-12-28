package canaryevidence

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/security/canaryprofile"
	"github.com/asabla/dataground/internal/security/canarysource"
)

func TestRunOwnsFinalEvidenceAndCleanup(t *testing.T) {
	t.Parallel()

	var cleanupRequests []CleanupRequest
	config := validConfig(func(_ context.Context, request CleanupRequest) error {
		cleanupRequests = append(cleanupRequests, request)
		return nil
	})
	result, err := Run(context.Background(), config)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal evidence: %v", err)
	}
	if bytes.Contains(encoded, []byte("inspected source")) {
		t.Fatalf("evidence retained source content: %s", encoded)
	}

	var record map[string]any
	if err := json.Unmarshal(encoded, &record); err != nil {
		t.Fatalf("decode evidence: %v", err)
	}
	if record["schemaVersion"] != canaryprofile.SchemaVersion || record["result"] != "passed" {
		t.Fatalf("unexpected final evidence = %v", record)
	}
	checks, ok := record["checks"].([]any)
	if !ok || len(checks) != 7 {
		t.Fatalf("checks = %v", record["checks"])
	}
	runRecord := record["run"].(map[string]any)
	if runRecord["id"] != config.RunID ||
		runRecord["canaryCommitment"] != config.CanaryCommitment {
		t.Fatalf("run = %v", runRecord)
	}
	resourcesRecord := runRecord["resources"].(map[string]any)
	if len(resourcesRecord) != 5 ||
		resourcesRecord["gateway"] != config.Resources.Gateway ||
		resourcesRecord["sandbox"] != config.Resources.Sandbox ||
		resourcesRecord["provider"] != config.Resources.Provider ||
		resourcesRecord["runtime"] != config.Resources.Runtime ||
		resourcesRecord["workspace"] != config.Resources.Workspace {
		t.Fatalf("resources = %v", resourcesRecord)
	}
	verifierRecord := runRecord["verifier"].(map[string]any)
	if verifierRecord["name"] != canaryprofile.VerifierName ||
		verifierRecord["version"] != canaryprofile.VerifierVersion {
		t.Fatalf("verifier = %v", verifierRecord)
	}
	profileRecord := record["profile"].(map[string]any)
	if len(profileRecord) != 10 ||
		profileRecord["openshellCommit"] != canaryprofile.OpenShellCommit ||
		profileRecord["providerProfileSourceSHA256"] != canaryprofile.ProviderProfileSHA256 ||
		profileRecord["runtimeVersion"] != canaryprofile.RuntimeVersion ||
		profileRecord["composeSHA256"] != canaryprofile.ComposeSHA256 ||
		profileRecord["gatewayConfigSHA256"] != canaryprofile.GatewayConfigSHA256 {
		t.Fatalf("profile = %v", profileRecord)
	}
	cleanupRecord := record["cleanup"].(map[string]any)
	for _, field := range []string{"sandbox", "providerBinding", "workspace"} {
		receipt := cleanupRecord[field].(map[string]any)
		if len(receipt) != 2 || receipt["status"] != cleanupStatusRemoved {
			t.Fatalf("cleanup %s = %v", field, receipt)
		}
	}
	if len(cleanupRequests) != 3 ||
		cleanupRequests[0].ResourceKind != "sandbox" ||
		cleanupRequests[1].ResourceKind != "provider" ||
		cleanupRequests[2].ResourceKind != "workspace" {
		t.Fatalf("cleanup requests = %v", cleanupRequests)
	}
	for _, request := range cleanupRequests {
		if request.RunID != config.RunID {
			t.Fatalf("cleanup request = %v", request)
		}
	}
}

func TestCandidateRunCollectsEverySurfaceAndCannotSerializeCertification(t *testing.T) {
	backend := &sourceBackend{}
	cleanups := 0
	config := validConfigWithBackend(func(context.Context, CleanupRequest) error { cleanups++; return nil }, backend)
	config.DiagnosticImage = "sha256:" + strings.Repeat("a", 64)
	result, err := Run(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	if backend.acquisitions != 7 || cleanups != 3 || result.evidence.Profile.SandboxImage != config.DiagnosticImage {
		t.Fatalf("candidate scan lost coverage, cleanup or actual image binding: sources=%d cleanup=%d", backend.acquisitions, cleanups)
	}
	if _, err := json.Marshal(result); !errors.Is(err, ErrDiagnosticSerialization) {
		t.Fatalf("candidate produced certification evidence: %v", err)
	}
}

func TestCandidateRunRetainsLeakAndCleanupDenials(t *testing.T) {
	for _, failure := range []string{"exposure", "cleanup", "image"} {
		t.Run(failure, func(t *testing.T) {
			backend := &sourceBackend{}
			cleanups := 0
			config := validConfigWithBackend(func(context.Context, CleanupRequest) error {
				cleanups++
				if failure == "cleanup" {
					return errors.New("private cleanup failure")
				}
				return nil
			}, backend)
			config.DiagnosticImage = "sha256:" + strings.Repeat("a", 64)
			if failure == "exposure" {
				backend.open = func(canarysource.Request) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("dataground-canary-v1:" + strings.Repeat("a", 43))), nil
				}
			}
			if failure == "image" {
				config.DiagnosticImage = "candidate:latest"
			}
			result, err := Run(context.Background(), config)
			if err == nil {
				t.Fatal("candidate scan accepted a failed boundary")
			}
			if _, err := json.Marshal(result); err == nil {
				t.Fatal("failed candidate produced evidence")
			}
			if failure == "image" {
				if backend.acquisitions != 0 || cleanups != 0 {
					t.Fatal("malformed image reached collection")
				}
			} else if cleanups != 3 {
				t.Fatalf("cleanup calls = %d", cleanups)
			}
		})
	}
}

func TestRunCleansUpAfterCollectionFailureAndStaysOpaque(t *testing.T) {
	t.Parallel()

	cleanupCalls := 0
	backend := &sourceBackend{
		open: func(request canarysource.Request) (io.ReadCloser, error) {
			if request.Surface == "sandbox-process" {
				return nil, errors.New("sensitive acquisition failure")
			}
			return io.NopCloser(strings.NewReader("safe")), nil
		},
	}
	config := validConfigWithBackend(func(context.Context, CleanupRequest) error {
		cleanupCalls++
		return nil
	}, backend)

	result, err := Run(context.Background(), config)
	if !errors.Is(err, ErrRunIncomplete) || !errors.Is(err, ErrCollection) {
		t.Fatalf("Run() error = %v", err)
	}
	if strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("Run() leaked source error: %v", err)
	}
	if cleanupCalls != 3 {
		t.Fatalf("cleanup calls = %d", cleanupCalls)
	}
	if _, marshalErr := json.Marshal(result); !errors.Is(marshalErr, ErrRunIncomplete) {
		t.Fatalf("marshal incomplete run error = %v", marshalErr)
	}
}

func TestRunCleansUpAfterCancellationWithRunContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cleanupCalls := 0
	config := validConfig(func(cleanupCtx context.Context, request CleanupRequest) error {
		cleanupCalls++
		if err := cleanupCtx.Err(); err != nil {
			t.Fatalf("cleanup context error = %v", err)
		}
		if request.RunID != "0123456789abcdef0123456789abcdef" {
			t.Fatalf("cleanup request = %v", request)
		}
		return nil
	})

	_, err := Run(ctx, config)
	if !errors.Is(err, ErrRunIncomplete) ||
		!errors.Is(err, ErrCollection) ||
		!errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v", err)
	}
	if cleanupCalls != 3 {
		t.Fatalf("cleanup calls = %d", cleanupCalls)
	}
}

func TestRunAttemptsEveryCleanupAndRejectsUncertainty(t *testing.T) {
	t.Parallel()

	var cleanupKinds []string
	config := validConfig(func(_ context.Context, request CleanupRequest) error {
		cleanupKinds = append(cleanupKinds, request.ResourceKind)
		if request.ResourceKind == "provider" {
			return errors.New("sensitive cleanup failure")
		}
		return nil
	})

	result, err := Run(context.Background(), config)
	if !errors.Is(err, ErrRunIncomplete) || !errors.Is(err, ErrCleanup) {
		t.Fatalf("Run() error = %v", err)
	}
	if strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("Run() leaked cleanup error: %v", err)
	}
	if strings.Join(cleanupKinds, ",") != "sandbox,provider,workspace" {
		t.Fatalf("cleanup order = %v", cleanupKinds)
	}
	if _, marshalErr := json.Marshal(result); !errors.Is(marshalErr, ErrRunIncomplete) {
		t.Fatalf("marshal uncertain run error = %v", marshalErr)
	}
}

func TestRunRejectsInvalidPlanBeforeCollectionOrCleanup(t *testing.T) {
	t.Parallel()

	for name, mutate := range map[string]func(*Config){
		"workspace": func(config *Config) {
			config.Resources.Workspace = "Invalid Workspace"
		},
		"unbound workspace": func(config *Config) {
			config.Resources.Workspace = "dg-canary-fedcba9876543210fedcba9876543210"
		},
		"unbound provider": func(config *Config) {
			config.Resources.Provider = "dg-canary-provider-fedcba9876543210fedcba9876543210"
		},
		"cleanup": func(config *Config) {
			config.Cleanup.Workspace = nil
		},
		"source": func(config *Config) {
			config.Sources = nil
		},
	} {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cleanups := 0
			backend := &sourceBackend{}
			config := validConfigWithBackend(func(context.Context, CleanupRequest) error {
				cleanups++
				return nil
			}, backend)
			mutate(&config)

			if _, err := Run(context.Background(), config); !errors.Is(err, ErrInvalidConfiguration) {
				t.Fatalf("Run() error = %v", err)
			}
			if backend.acquisitions != 0 || cleanups != 0 {
				t.Fatalf(
					"side effects before validation: acquisitions=%d cleanups=%d",
					backend.acquisitions,
					cleanups,
				)
			}
		})
	}
}

func TestRunRejectsNilContext(t *testing.T) {
	t.Parallel()

	//lint:ignore SA1012 Deliberately exercise the documented nil-context rejection.
	if _, err := Run(nil, validConfig(func(context.Context, CleanupRequest) error {
		return nil
	})); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestRunRejectsClockRegression(t *testing.T) {
	t.Parallel()

	times := []time.Time{
		time.Date(2026, time.July, 25, 12, 0, 1, 0, time.UTC),
		time.Date(2026, time.July, 25, 12, 0, 0, 0, time.UTC),
	}
	index := 0
	result, err := runEvidence(context.Background(), validConfig(func(context.Context, CleanupRequest) error {
		return nil
	}), func() time.Time {
		value := times[index]
		index++
		return value
	})
	if !errors.Is(err, ErrClock) || !errors.Is(err, ErrRunIncomplete) {
		t.Fatalf("runEvidence() error = %v", err)
	}
	if _, marshalErr := json.Marshal(result); !errors.Is(marshalErr, ErrRunIncomplete) {
		t.Fatalf("marshal regressed run error = %v", marshalErr)
	}
}

func validConfig(cleanup CleanupFunc) Config {
	return validConfigWithBackend(cleanup, &sourceBackend{})
}

func validConfigWithBackend(cleanup CleanupFunc, backend *sourceBackend) Config {
	resources := Resources{
		Gateway:   "dataground-gateway",
		Sandbox:   "sandbox-credential-check",
		Provider:  "dg-canary-provider-0123456789abcdef0123456789abcdef",
		Runtime:   "runtime-invocation",
		Workspace: "dg-canary-0123456789abcdef0123456789abcdef",
	}
	digest := sha256.Sum256([]byte("dataground-canary-v1:" + strings.Repeat("a", 43)))
	commitment := "sha256:" + hex.EncodeToString(digest[:])
	sources, err := canarysource.New(canarysource.Config{
		RunID:            "0123456789abcdef0123456789abcdef",
		CanaryCommitment: commitment,
		Resources: canarysource.ResourceNames{
			Gateway:  resources.Gateway,
			Sandbox:  resources.Sandbox,
			Provider: resources.Provider,
			Runtime:  resources.Runtime,
		},
		OpenShell: backend,
		Docker:    backend,
		Runtime:   backend,
	})
	if err != nil {
		panic(err)
	}
	return Config{
		RunID:            "0123456789abcdef0123456789abcdef",
		CanaryCommitment: commitment,
		Resources:        resources,
		Sources:          sources,
		Cleanup: Cleanup{
			Sandbox:         cleanup,
			ProviderBinding: cleanup,
			Workspace:       cleanup,
		},
	}
}

type sourceBackend struct {
	acquisitions int
	open         func(canarysource.Request) (io.ReadCloser, error)
}

func (backend *sourceBackend) acquire(request canarysource.Request) (io.ReadCloser, error) {
	backend.acquisitions++
	if backend.open != nil {
		return backend.open(request)
	}
	return io.NopCloser(strings.NewReader("inspected source " + request.Surface)), nil
}

func (backend *sourceBackend) OpenSandboxProcess(
	_ context.Context,
	request canarysource.Request,
) (io.ReadCloser, error) {
	return backend.acquire(request)
}

func (backend *sourceBackend) OpenSandboxEnvironment(
	_ context.Context,
	request canarysource.Request,
) (io.ReadCloser, error) {
	return backend.acquire(request)
}

func (backend *sourceBackend) OpenSandboxFilesystem(
	_ context.Context,
	request canarysource.Request,
) (io.ReadCloser, error) {
	return backend.acquire(request)
}

func (backend *sourceBackend) OpenSandboxLogs(
	_ context.Context,
	request canarysource.Request,
) (io.ReadCloser, error) {
	return backend.acquire(request)
}

func (backend *sourceBackend) OpenProviderArguments(
	_ context.Context,
	request canarysource.Request,
) (io.ReadCloser, error) {
	return backend.acquire(request)
}

func (backend *sourceBackend) OpenGatewayLogs(
	_ context.Context,
	request canarysource.Request,
) (io.ReadCloser, error) {
	return backend.acquire(request)
}

func (backend *sourceBackend) OpenRuntimeErrors(
	_ context.Context,
	request canarysource.Request,
) (io.ReadCloser, error) {
	return backend.acquire(request)
}

func TestQualificationRequiresEverySampleAndStillCleansUp(t *testing.T) {
	for _, surface := range []string{"sandbox-process", "sandbox-environment", "sandbox-filesystem", "provider-arguments", "gateway-logs", "sandbox-logs", "runtime-errors"} {
		t.Run(surface, func(t *testing.T) {
			cleaned := 0
			config := validConfigWithBackend(func(context.Context, CleanupRequest) error { cleaned++; return nil }, &sourceBackend{open: func(request canarysource.Request) (io.ReadCloser, error) {
				input := "inspected"
				if request.Surface == surface {
					input = ""
				}
				return io.NopCloser(strings.NewReader(input)), nil
			}})
			config.Qualification = canaryprofile.Release0114
			result, err := Run(t.Context(), config)
			if !errors.Is(err, ErrCollection) || cleaned != 3 {
				t.Fatalf("missing sample: %v, cleanup count %d", err, cleaned)
			}
			if _, err := result.QualificationCollection(); err == nil {
				t.Fatal("released incomplete collection")
			}
		})
	}
}

func TestQualificationSelectsOnlyTheRequestedEvidenceProfile(t *testing.T) {
	for _, version := range []string{canaryprofile.Release0112, canaryprofile.Release0114, "latest", "0.1.13", "0.0.86"} {
		config := validConfig(func(context.Context, CleanupRequest) error { return nil })
		config.Qualification = version
		result, err := Run(t.Context(), config)
		profile, allowed := canaryprofile.Qualification(version)
		if !allowed {
			if !errors.Is(err, ErrInvalidConfiguration) {
				t.Fatalf("accepted version %q", version)
			}
			continue
		}
		if err != nil || result.evidence.Profile.GatewayImage != profile.GatewayImage {
			t.Fatalf("incorrect profile for %s: %v", version, err)
		}
		if _, err := result.QualificationCollection(); err != nil {
			t.Fatal(err)
		}
		if _, err := json.Marshal(result); !errors.Is(err, ErrQualificationSerialization) {
			t.Fatal("qualification escaped as historical evidence")
		}
	}
}

func TestCandidateCollectionCannotBeUsedAsStockQualification(t *testing.T) {
	for _, version := range []string{canaryprofile.Release0112, canaryprofile.Release0114, ""} {
		config := validConfig(func(context.Context, CleanupRequest) error { return nil })
		config.Qualification, config.DiagnosticImage = version, "sha256:"+strings.Repeat("b", 64)
		result, err := Run(t.Context(), config)
		if version == canaryprofile.Release0112 && !errors.Is(err, ErrInvalidConfiguration) {
			t.Fatal("mixed release accepted")
		}
		if _, err := result.QualificationCollection(); err == nil {
			t.Fatal("candidate leaked into stock qualification")
		}
		if _, err := json.Marshal(result); err == nil {
			t.Fatal("candidate leaked into historical evidence")
		}
		data, err := result.CandidateCollection()
		if version == canaryprofile.Release0114 {
			if err != nil || !strings.Contains(string(data), config.DiagnosticImage) {
				t.Fatal("candidate identity lost")
			}
		} else if err == nil {
			t.Fatal("wrong candidate release")
		}
	}
}
