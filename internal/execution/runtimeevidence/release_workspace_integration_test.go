package runtimeevidence

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/execution/openshell"
	"github.com/asabla/dataground/internal/security/canaryprofile"
)

// The isolated workflow owns the gateway and synthetic provider. This test
// owns the execution and exercises native commands without starting a turn.
func TestOpenShell0114NativeWorkspace(t *testing.T) {
	runID := os.Getenv("DATAGROUND_TEST_0114_RUN_ID")
	image := os.Getenv("DATAGROUND_TEST_0114_IMAGE")
	if runID == "" && image == "" {
		t.Skip("requires the isolated OpenShell 0.1.14 native fixture")
	}
	binary := os.Getenv("DATAGROUND_TEST_OPENSHELL_BINARY")
	root := os.Getenv("DATAGROUND_TEST_RUNTIME_TOPOLOGY_ROOT")
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || !runIDPattern.MatchString(runID) ||
		!commitmentPattern.MatchString(image) || binary == "" || root == "" {
		t.Fatal("incomplete OpenShell 0.1.14 native fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	resources := namesForRun(runID)
	profiles, err := execution.NewProviderProfileRegistry([]string{resources.Provider})
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	workspace, err := newRuntimeLauncherWorkspace(parent, runID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := workspace.Cleanup(context.Background(), CleanupRequest{RunID: runID, ResourceKind: "workspace", ResourceName: resources.Workspace}); err != nil {
			t.Error("native fixture host workspace cleanup failed")
		}
	})
	owned := workspace.(*runtimeLauncherWorkspace)
	store := execution.NewMemoryStateStore()
	provider := openshell.New(openshell.Config{
		Binary: binary, ExpectedVersion: canaryprofile.Release0114,
		PolicyWorkspace: owned.policy, ExportWorkspace: owned.export,
		StateStore: store, ProviderProfiles: profiles,
	}, openshell.ExecRunner{Environment: []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}})
	if err := provider.Check(ctx); err != nil {
		t.Fatal("release CLI version check failed")
	}
	policy, err := readRuntimeLauncherPolicy(LauncherConfig{
		RepositoryRoot: root, candidateImage: image, policyProfile: RosettaRuntimePolicyProfile,
	})
	if err != nil {
		t.Fatal(err)
	}
	creator, err := NewExecutionCreator(ExecutionCreationConfig{
		RunID: runID, Provider: provider, Store: store, Policy: policy,
		diagnosticImage: image, policyProfile: RosettaRuntimePolicyProfile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := creator.Create(ctx); err != nil {
		t.Fatal("release sandbox creation failed", err)
	}
	t.Cleanup(func() {
		if err := creator.Cleanup(context.Background(), CleanupRequest{RunID: runID, ResourceKind: "sandbox", ResourceName: resources.Sandbox}); err != nil {
			t.Error("release sandbox termination was not confirmed")
		}
	})
	verifyProviderBoundRuntime(t, ctx, runID, provider, candidateChecks{source: true, changes: true, owner: true})
}
