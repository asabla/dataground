package canarylauncher

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/asabla/dataground/internal/security/canaryharness"
	"github.com/asabla/dataground/internal/security/canaryprofile"
)

func TestQualificationArchiveRequiresExactInputs(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyQualificationArchive(root); err != nil {
		t.Fatalf("checked archive is invalid: %v", err)
	}

	snapshot := t.TempDir()
	path := filepath.Join(snapshot, canaryprofile.QualificationManifest)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(root, canaryprofile.QualificationManifest))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyQualificationArchive(snapshot); !errors.Is(err, ErrTopologyDrift) {
		t.Fatalf("archive with missing inputs: %v", err)
	}
}

func TestQualificationRequiresEmptyDockerSandboxNamespace(t *testing.T) {
	for _, test := range []struct {
		name      string
		container hostCommandResult
		volume    hostCommandResult
		wantError bool
	}{
		{name: "removed"},
		{name: "container remains", container: hostCommandResult{output: "sandbox"}, wantError: true},
		{name: "volume remains", volume: hostCommandResult{output: "sandbox-data"}, wantError: true},
		{name: "observation failed", volume: hostCommandResult{err: errors.New("unavailable")}, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			names, err := canaryharness.NamesForRun(testRunID)
			if err != nil {
				t.Fatal(err)
			}
			runner := &fakeCommandRunner{results: []hostCommandResult{{}, {}, {}, test.container, test.volume}}
			host, err := newComposeHost(testRunID, names, "/usr/bin/docker", "/workspace/docker-compose.yml",
				"/workspace/gateway-state", "/workspace/gateway-jwt", 1000, 1000, 999, runner)
			if err != nil {
				t.Fatal(err)
			}
			host.active = true
			host.sandboxNamespace = names.Workspace
			if err := host.Stop(context.Background()); errors.Is(err, ErrLaunch) != test.wantError || host.removed == test.wantError {
				t.Fatalf("Stop() = %v, removed = %t", err, host.removed)
			}
			label := "label=openshell.sandbox_namespace=" + names.Workspace
			if !reflect.DeepEqual(runner.calls[3].args, []string{"ps", "--all", "--quiet", "--filter", label}) {
				t.Fatalf("sandbox observation arguments: %v", runner.calls[3].args)
			}
			if test.container.output == "" && !reflect.DeepEqual(runner.calls[4].args, []string{"volume", "ls", "--quiet", "--filter", label}) {
				t.Fatalf("sandbox volume observation arguments: %v", runner.calls[4].args)
			}
		})
	}
}

func TestQualificationResultWithholdsIncompleteRun(t *testing.T) {
	if _, err := json.Marshal(QualificationResult{}); !errors.Is(err, ErrLaunch) {
		t.Fatalf("incomplete qualification can be serialized: %v", err)
	}
	if _, err := RunQualification(context.Background(), Config{supervisorCandidateImage: "sha256:different"}); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("qualification accepts an alternate supervisor: %v", err)
	}
}
