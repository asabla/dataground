package main

import (
	"context"
	"encoding/json"
	"maps"
	"strconv"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/execution/runtimeevidence"
)

const standalone0114Profile = "openshell-0114-codex-workspace-export-development/v1"

func TestOwnedWorkerRejectsStandaloneMigration(t *testing.T) {
	config, plan, values := ownedWorkspaceFixture(t)
	for name, value := range map[string]string{
		"DATAGROUND_OPENSHELL_EXPECTED_VERSION":  "0.1.14",
		"DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE": standalone0114Profile,
	} {
		changed := maps.Clone(values)
		changed[name] = value
		if _, err := loadWorkerConfig(mapEnvironment(changed)); err == nil {
			t.Fatalf("standalone migration allowed through %s", name)
		}
	}
	plan.ImageReference = "ghcr.io/asabla/dataground-codex-candidate@sha256:" + strings.Repeat("9", 64)
	if _, err := config.workspaceConfiguration(plan); err == nil {
		t.Fatal("candidate image replaced the pinned workspace plan")
	}

	// Even with matching target, image, model and helper contracts, v5 grants
	// no worker authority. Test each additional field on a valid v4 receipt too.
	current := ownedAcceptanceReceipt(*config.localAcceptance)
	standalone := maps.Clone(current)
	delete(standalone, "supervisorLocalImageId")
	standalone["profile"] = standalone0114Profile
	standalone["supervisorImage"] = "quay.io/ai-openshell/supervisor@sha256:" + strings.Repeat("8", 64)
	cases := map[string]map[string]any{"standalone": standalone}
	for field, value := range map[string]any{
		"openShellVersion": "0.1.14", "governedWorkerEligible": false,
		"credentialScanSHA256": strings.Repeat("7", 64), "profileSHA256": strings.Repeat("6", 64),
	} {
		standalone[field] = value
		mixed := maps.Clone(current)
		mixed[field] = value
		cases[field] = mixed
	}
	for name, receipt := range cases {
		t.Run(name, func(t *testing.T) {
			worker := newMigrationWorker(t, config, current)
			worker.requireAccess(t, true)
			observed := worker.deployment.checks.Load()
			if observed != 3 {
				t.Fatal("missing deployment observation at readiness, startup or export")
			}
			worker.receipt = receipt
			worker.requireAccess(t, false)
			if worker.deployment.checks.Load() != observed {
				t.Fatal("rejected evidence reached the deployment observer")
			}
		})
	}
}

func TestOwnedWorkerRollbackRequiresFreshAcceptance(t *testing.T) {
	config, plan, values := ownedWorkspaceFixture(t)
	current := ownedAcceptanceReceipt(*config.localAcceptance)
	worker := newMigrationWorker(t, config, current)
	worker.requireAccess(t, true)
	worker.deployment.check = func(context.Context) error { return ErrRuntimeCertificationUnavailable }
	worker.requireAccess(t, false)
	worker.deployment.check = nil
	worker.requireAccess(t, false)
	if err := worker.resources.Close(); err != nil || worker.deployment.closes.Load() != 1 {
		t.Fatal("failed worker retained deployment handles", err)
	}

	// Roll back the runtime selection without rolling back revocation state.
	values["DATAGROUND_OPENSHELL_EXPECTED_VERSION"] = governedOpenShellVersion
	values["DATAGROUND_LOCAL_RUNTIME_MINIMUM_GENERATION"] = strconv.FormatUint(config.localAcceptance.minimumGeneration+1, 10)
	values["DATAGROUND_LOCAL_RUNTIME_REJECTED_IDS"] = current["acceptanceId"].(string)
	values["DATAGROUND_LOCAL_RUNTIME_ENVELOPE_SHA256"] = strings.Repeat("5", 64)
	restored, err := loadWorkerConfig(mapEnvironment(values))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restored.workspaceConfiguration(plan); err != nil {
		t.Fatal("original plan rejected", err)
	}
	renewed := ownedAcceptanceReceipt(*restored.localAcceptance)
	replacement := newMigrationWorker(t, restored, renewed)
	replacement.requireAccess(t, false) // Rejected ID at the current generation.
	renewed["acceptanceId"] = "rtlocal_abcdefghijklmnopqrst"
	renewed["generation"] = current["generation"]
	replacement.requireAccess(t, false) // New ID below the generation floor.
	if replacement.deployment.checks.Load() != 0 {
		t.Fatal("stale evidence reached deployment")
	}
	renewed["generation"] = restored.localAcceptance.minimumGeneration
	replacement.requireAccess(t, true)
	if replacement.deployment.checks.Load() != 3 {
		t.Fatal("rollback reused the failed deployment observation")
	}
	worker.requireAccess(t, false)
}

// Only the verification subprocess, observed gateway and native effects are
// synthetic. Readiness, receipt parsing and the provider gates run unchanged.
type migrationWorker struct {
	resources  workerResources
	deployment fakeRuntimeDeployment
	effects    ownedWorkerProvider
	provider   certifiedExecutionProvider
	receipt    map[string]any
}

func newMigrationWorker(t *testing.T, config workerConfig, receipt map[string]any) *migrationWorker {
	t.Helper()
	w := &migrationWorker{receipt: receipt}
	checker := &localRuntimeAcceptanceChecker{
		config: *config.localAcceptance,
		run: func(_ context.Context, _ string, args, _ []string) ([]byte, error) {
			if len(args) < 12 || args[1] != "verify" || args[7] != config.localAcceptance.envelopeSHA256 {
				t.Fatal("unexpected verifier or envelope")
			}
			return json.Marshal(w.receipt)
		},
		observe: func(pins runtimeevidence.ObservedDockerTopologyConfig) (runtimeDeploymentObservation, error) {
			if pins != config.localAcceptance.strict.topology {
				t.Fatal("deployment pins changed")
			}
			return &w.deployment, nil
		},
	}
	w.resources.readiness, w.resources.runtimeAcceptance = checker, checker
	w.provider = certifiedExecutionProvider{ExecutionProvider: &w.effects, target: config.runtimeTarget(), workspaceExport: config.exportEnabled(), readiness: checker}
	t.Cleanup(func() {
		if err := w.resources.Close(); err != nil {
			t.Error(err)
		}
	})
	return w
}

func (w *migrationWorker) requireAccess(t *testing.T, allowed bool) {
	t.Helper()
	ctx := t.Context()
	ref := execution.ExecutionRef{IsolationDomainID: w.provider.target.isolationDomainID, ID: "exe_0123456789abcdefghij"}
	starts, captures := w.effects.starts, w.effects.captures
	ready := w.resources.Ready(ctx)
	_, start := w.provider.StartOwnedRuntime(ctx, ref)
	_, export := w.provider.ExportWorkspaceChanges(ctx, ref, nil)
	if allowed {
		if ready != nil || start != nil || export != nil || w.effects.starts != starts+1 || w.effects.captures != captures+1 {
			t.Fatal("valid worker did not reach owned effects", ready, start, export)
		}
	} else if ready != ErrRuntimeCertificationUnavailable || start != ErrRuntimeCertificationUnavailable || export != ErrRuntimeCertificationUnavailable || w.effects.starts != starts || w.effects.captures != captures {
		t.Fatal("worker retained readiness or effect authority", ready, start, export)
	}
}
