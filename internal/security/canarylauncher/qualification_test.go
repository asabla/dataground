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
	profile, _ := canaryprofile.Qualification(canaryprofile.Release0112)
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyQualificationArchive(root, profile); err != nil {
		t.Fatalf("checked archive is invalid: %v", err)
	}

	snapshot := t.TempDir()
	path := filepath.Join(snapshot, profile.Manifest())
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(root, profile.Manifest()))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyQualificationArchive(snapshot, profile); !errors.Is(err, ErrTopologyDrift) {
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
	if _, err := RunQualification(context.Background(), Config{supervisorCandidateImage: "sha256:different"}, canaryprofile.Release0112, ""); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("qualification accepts an alternate supervisor: %v", err)
	}
}

func TestQualificationProfilesMatchArchivedTopologies(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"0.1.12", "0.1.14"} {
		profile, ok := canaryprofile.Qualification(version)
		if !ok || profile.Version != version || (profile.Tools != nil) != (version == "0.1.14") {
			t.Fatalf("incorrect profile for %s", version)
		}
		current := version == "0.1.14"
		if !profile.AllowsWorkload("") || profile.AllowsWorkload("local") != current || profile.RequireAllSamples != current {
			t.Fatalf("incorrect workload or sample requirements for %s", version)
		}
		if current && profile.LocalScanVersion != "dataground.dev.openshell-0114-local-scan/v1" {
			t.Fatal("candidate scan lost its distinct schema")
		}
		if err := verifyQualificationArchive(root, profile); err != nil {
			t.Fatal(err)
		}
		for path, digest := range map[string]string{"docker-compose.yml": profile.ComposeSHA256, "gateway.toml": profile.GatewayConfigSHA256} {
			if _, err := readVerifiedFile(filepath.Join(root, profile.Topology(), path), digest); err != nil {
				t.Fatalf("%s %s: %v", version, path, err)
			}
		}
	}
}

func TestQualificationFreezesOnlyVerifiedToolsAndRemovesPartialCopies(t *testing.T) {
	for _, changed := range []string{"none", "openshell", "openshell-driver-docker", "openshell-sandbox", "symlink"} {
		t.Run(changed, func(t *testing.T) {
			workspace, err := openTopologyWorkspace(topologyRoot(t), testRunID, []byte("compose"), []byte("gateway"))
			if err != nil {
				t.Fatal(err)
			}
			source := t.TempDir()
			cli := filepath.Join(source, "openshell")
			pins := canaryprofile.QualificationTools{CLI: sha256Hex([]byte("openshell")), DockerDriver: sha256Hex([]byte("openshell-driver-docker")), SandboxRuntime: sha256Hex([]byte("openshell-sandbox"))}
			for _, name := range []string{"openshell", "openshell-driver-docker", "openshell-sandbox"} {
				path := filepath.Join(source, name)
				value := name
				if name == changed {
					value = "substituted"
				}
				if changed == "symlink" && name == "openshell-sandbox" {
					if err := os.Symlink(cli, path); err != nil {
						t.Fatal(err)
					}
					pins.SandboxRuntime = pins.CLI
					continue
				}
				if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			frozen, err := workspace.installQualificationTools(cli, source, pins)
			if changed == "none" {
				if err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(source); err != nil {
					t.Fatal(err)
				}
				for _, path := range []string{frozen, filepath.Join(workspace.path, "tools/libexec/openshell-driver-docker"), filepath.Join(workspace.path, "tools/libexec/openshell-sandbox")} {
					info, err := os.Stat(path)
					if err != nil || info.Mode().Perm() != 0o500 {
						t.Fatalf("unsafe frozen tool: %v", err)
					}
					data, err := os.ReadFile(path)
					if err != nil || string(data) != filepath.Base(path) {
						t.Fatal("incorrect frozen executable")
					}
				}
			} else if !errors.Is(err, ErrTopologyDrift) || frozen != "" {
				t.Fatalf("accepted changed tool: %v", err)
			}
			if err := workspace.Cleanup(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(workspace.path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("left topology behind")
			}
		})
	}
}
