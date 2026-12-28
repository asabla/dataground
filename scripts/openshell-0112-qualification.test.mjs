import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import test from "node:test";

import {
  qualificationContract,
  verifyQualification,
  verifyReceipt,
  workflowIdentity,
} from "./check-openshell-0112-qualification.mjs";
import { representativeEvidence, verifyEvidence } from "./check-openshell-credential-evidence.mjs";

const contract = await qualificationContract();

test("the retained qualification receipt matches the verified main-branch attempt", async () => {
  const bytes = await readFile(
    new URL(
      "../deploy/openshell/evidence/openshell-0112-synthetic-qualification-52284621408-1.json",
      import.meta.url,
    ),
  );
  assert.equal(
    createHash("sha256").update(bytes).digest("hex"),
    "0f5809fd0a6e42f03b9978f890d42142632cea8d62d24890bc3d04ac3667d436",
  );
  assert.deepEqual(
    verifyReceipt(JSON.parse(bytes), contract, {
      repository: "asabla/dataground",
      path: ".github/workflows/openshell-0112-qualification.yml",
      revision: "47e6cd396606bf0bc3aa417322ffa5f56bf29d29",
      runID: "52284621408",
      attempt: "1",
      event: "push",
    }),
    [],
  );
});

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
