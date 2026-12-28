package runtimeevidence

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/security/canarylauncher"
	"github.com/asabla/dataground/internal/security/canaryprofile"
)

func releaseBundle(t *testing.T) string {
	t.Helper()
	dir := writeRuntimeCredentialBundle(t)
	for _, name := range []string{"refresh_token", "id_token"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestReleaseDiagnosticNeedsFreshScanBeforeCredentialAdoption(t *testing.T) {
	dir := releaseBundle(t)
	_, err := LaunchReleaseDiagnostic(t.Context(), ReleaseDiagnosticConfig{SourceCommit: strings.Repeat("a", 40), CredentialDirectory: dir, Model: "test", ScanSHA256: strings.Repeat("b", 64)})
	if !errors.Is(err, ErrLauncherConfiguration) {
		t.Fatal("empty scan accepted")
	}
	if _, err := NewRuntimeCredentialSource(CredentialSourceConfig{Directory: dir}); err == nil {
		t.Fatal("legacy bundle accepted two files")
	}
	if _, err := NewRuntimeCredentialSource(CredentialSourceConfig{Directory: writeRuntimeCredentialBundle(t), release0114: true}); err == nil {
		t.Fatal("release adopted surplus credentials")
	}
	source, err := NewRuntimeCredentialSource(CredentialSourceConfig{Directory: dir, release0114: true})
	if err != nil {
		t.Fatal(err)
	}
	creds, err := source.load(t.Context())
	if err != nil || string(creds.AccessToken) != "access-value" || string(creds.AccountID) != "account-value" || creds.RefreshToken != nil || creds.IDToken != nil {
		t.Fatal("wrong release keys")
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("bundle not consumed")
	}
}

func TestReleaseDiagnosticSerialization(t *testing.T) {
	result := syntheticOwnedDiagnostic(t, true)
	if _, err := json.Marshal(LocalDiagnosticResult{result: result}); err == nil {
		t.Fatal("stock supervisor accepted as patched candidate")
	}
	release := releaseBinding{gateway: "dg-canary-gateway-" + result.record.Run.ID, rendered: strings.Repeat("b", 64), scan: strings.Repeat("d", 64)}
	record := LocalDiagnosticResult{result: result, release: &release}
	data, err := json.Marshal(record)
	var got localDiagnosticRecord
	if err != nil || json.Unmarshal(data, &got) != nil {
		t.Fatal("v9 serialization failed", err)
	}
	profileBytes, err := os.ReadFile("../../../deploy/openshell/runtime-0114-profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if got.ProfileSHA256 != fmt.Sprintf("%x", sha256.Sum256(profileBytes)) {
		t.Fatal("diagnostic does not bind the checked 0.1.14 release profile")
	}
	profile, _ := canaryprofile.Qualification(canaryprofile.Release0114)
	if got.SchemaVersion != "dataground.dev.openshell-runtime-diagnostic/v9" || got.CredentialScanSHA256 != release.scan ||
		got.Run.Resources.Gateway != release.gateway || got.Profile.RenderedGatewaySHA256 != release.rendered || got.Profile.SupervisorImage != profile.SupervisorImage ||
		got.SupervisorCandidate != nil || got.GatewayCleanup != "removed" || got.CertificationEligible || got.Profile.ProviderProfileSourceSHA256 != profile.ProviderProfileSHA256 {
		t.Fatal("incorrect release evidence")
	}
	for _, change := range []func(*LocalDiagnosticResult){
		func(r *LocalDiagnosticResult) { r.release.scan = "" },
		func(r *LocalDiagnosticResult) { r.release.gateway = "dg-runtime-gateway-" + result.record.Run.ID },
		func(r *LocalDiagnosticResult) { r.result = syntheticOwnedDiagnostic(t, false) },
		func(r *LocalDiagnosticResult) { r.result.workspaceExport = nil },
		func(r *LocalDiagnosticResult) { r.result.complete = false },
	} {
		modified := record
		binding := release
		modified.release = &binding
		change(&modified)
		if _, err := json.Marshal(modified); err == nil {
			t.Fatal("incomplete or legacy record escaped")
		}
	}
}

// Use the production launcher with synthetic files and no model harness. A
// setup failure or uncertain teardown cannot pass as the intentional stop.
func TestReleaseDiagnosticSetup(t *testing.T) {
	image := os.Getenv("DATAGROUND_TEST_0114_SETUP_IMAGE")
	if image == "" {
		t.Skip("requires the disposable candidate gateway")
	}
	scratch := t.TempDir()
	if err := os.Chmod(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	config := ReleaseDiagnosticConfig{
		Launcher: canarylauncher.Config{RepositoryRoot: os.Getenv("DATAGROUND_TEST_RUNTIME_TOPOLOGY_ROOT"), WorkspaceRoot: scratch, OpenShellBinary: os.Getenv("DATAGROUND_TEST_OPENSHELL_BINARY")},
		Tools:    os.Getenv("DATAGROUND_TEST_0114_TOOLS"), SourceCommit: strings.Repeat("a", 40),
		Model: "synthetic", CredentialDirectory: releaseBundle(t),
	}
	deps := defaultLauncherDependencies()
	stopped := false
	deps.newHarness = func(LauncherConfig, string, execution.Execution, launcherPorts, launcherProviderBinding, launcherExecutionCreator, launcherWorkspace) (launcherHarness, error) {
		stopped = true
		return nil, ErrLauncherRun
	}
	result, err := runReleaseDiagnostic(context.Background(), config, image, deps)
	var failure *LocalDiagnosticError
	if !stopped || !errors.As(err, &failure) || failure.stage != "harness" {
		t.Fatalf("expected synthetic stop before model harness: %v", err)
	}
	if _, err := json.Marshal(result); err == nil {
		t.Fatal("partial result serialized")
	}
	if _, err := os.Lstat(config.CredentialDirectory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("bundle remains")
	}
	entries, err := os.ReadDir(scratch)
	if err != nil || len(entries) != 0 {
		t.Fatal("diagnostic topology remains")
	}
}
