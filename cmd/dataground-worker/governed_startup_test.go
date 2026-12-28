package main

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/asabla/dataground/internal/execution/openshell"
)

func TestWorkerStartupReleasesPolicyWorkspaceWhenExportIsUnavailable(t *testing.T) {
	root := t.TempDir()
	config := workerConfig{
		policyWorkspace: filepath.Join(root, "policy"), exportWorkspace: filepath.Join(root, "export"),
		maximumArtifactBytes: 1024,
	}
	busy, err := openshell.OpenExportWorkspace(config.exportWorkspace, config.maximumArtifactBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = busy.Close() })

	var resources workerResources
	err = resources.openWorkspaces(config)
	if !errors.Is(err, openshell.ErrExportWorkspaceBusy) {
		t.Fatalf("startup error = %v, want busy export workspace", err)
	}
	if resources.policyWorkspace != nil || resources.exportWorkspace != nil {
		t.Fatal("partial workspace acquisition transferred ownership")
	}
	reopened, err := openshell.OpenPolicyWorkspace(config.policyWorkspace)
	if err != nil {
		t.Fatalf("policy workspace was left locked: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}
