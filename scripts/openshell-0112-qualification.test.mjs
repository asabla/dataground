import assert from "node:assert/strict";
import test from "node:test";

import {
  qualificationContract,
  verifyQualification,
  verifyReceipt,
  workflowIdentity,
} from "./check-openshell-0112-qualification.mjs";
import { representativeEvidence, verifyEvidence } from "./check-openshell-credential-evidence.mjs";

const contract = await qualificationContract();

function fixture() {
  const collection = representativeEvidence();
  const { id, resources } = collection.run;
  resources.gateway = `dg-canary-gateway-${id}`;
  resources.runtime = `dg-canary-runtime-${id}`;
  for (const check of collection.checks) {
    check.resource.name = resources[check.resource.kind];
  }
  collection.profile = { ...contract.profile };
  return { ...contract.envelope, collection };
}

test("0.1.12 qualification and historical v3 require distinct profiles", () => {
  const report = fixture();
  assert.deepEqual(verifyQualification(report, contract), []);
  assert.notDeepEqual(verifyEvidence(report), []);
  assert.notDeepEqual(verifyEvidence(report.collection), []);
  assert.notDeepEqual(
    verifyQualification({ ...report, collection: representativeEvidence() }, contract),
    [],
  );
});

test("qualification requires exact release inputs, every scan and confirmed teardown", () => {
  for (const change of [
    (report) => (report.schemaVersion = "dataground.dev.openshell-0112-synthetic-qualification/v1"),
    (report) => (report.openShellVersion = "0.1.13"),
    (report) => (report.credentialSource = "local"),
    (report) => (report.policySHA256 = "0".repeat(64)),
    (report) => (report.sandboxRuntimeImage = contract.profile.sandboxImage),
    (report) => (report.collection.profile.composeSHA256 = "0".repeat(64)),
    (report) => (report.collection.profile.gatewayConfigSHA256 = "0".repeat(64)),
    (report) => (report.collection.checks[0].matches = 1),
    (report) => (report.collection.checks[0].inspectedBytes = 0),
    (report) => {
      report.collection.checks.find((check) => check.surface === "sandbox-logs").inspectedBytes = 0;
    },
    (report) => report.collection.checks.pop(),
    (report) => (report.collection.cleanup.workspace.status = "unknown"),
    (report) => (report.gatewayCleanup = "unknown"),
    (report) => (report.governedWorkerEligible = true),
  ]) {
    const report = fixture();
    change(report);
    assert.notDeepEqual(verifyQualification(report, contract), []);
  }
});

test("workflow receipt binds the dedicated path, exact revision and attempt", () => {
  const env = {
    GITHUB_REPOSITORY: "asabla/dataground",
    GITHUB_REF: "refs/heads/main",
    GITHUB_WORKFLOW_REF:
      "asabla/dataground/.github/workflows/openshell-0112-qualification.yml@refs/heads/main",
    GITHUB_SHA: "a".repeat(40),
    GITHUB_RUN_ID: "42",
    GITHUB_RUN_ATTEMPT: "2",
    GITHUB_EVENT_NAME: "push",
  };
  const workflow = workflowIdentity(env);
  const receipt = { qualification: fixture(), workflow };
  assert.deepEqual(verifyReceipt(receipt, contract, workflow), []);
  assert.notDeepEqual(verifyReceipt({ ...receipt, extra: true }, contract), []);
  assert.notDeepEqual(
    verifyReceipt({ ...receipt, workflow: { ...workflow, attempt: "1" } }, contract, workflow),
    [],
  );
  assert.notDeepEqual(
    verifyReceipt({ ...receipt, workflow: { ...workflow, revision: "HEAD" } }, contract),
    [],
  );
  assert.throws(() => workflowIdentity({ ...env, GITHUB_WORKFLOW_REF: "other.yml" }));
});
