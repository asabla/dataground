import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { representativeEvidence, verifyEvidence } from "./check-openshell-credential-evidence.mjs";
import {
  qualificationContract,
  verifyQualification,
  verifyReceipt,
  workflowIdentity,
} from "./openshell-qualification.mjs";

const contract = await qualificationContract("0.1.12");
const current = await qualificationContract("0.1.14");

for (const { version, contract: selected, releaseID, runID, revision, digest } of [
  {
    version: "0.1.12",
    contract,
    releaseID: "0112",
    runID: "52284621408",
    revision: "47e6cd396606bf0bc3aa417322ffa5f56bf29d29",
    digest: "0f5809fd0a6e42f03b9978f890d42142632cea8d62d24890bc3d04ac3667d436",
  },
  {
    version: "0.1.14",
    contract: current,
    releaseID: "0114",
    runID: "52313906580",
    revision: "d63fdd3a82e88bff711f4543bff20e34234bface",
    digest: "02911f10438f0776252c1ba212f7592b8f2a16de39c5671f07cc6a5249dc1d93",
  },
]) {
  test(`the retained ${version} receipt matches the verified main-branch attempt`, async () => {
    const bytes = await readFile(
      new URL(
        `../deploy/openshell/evidence/openshell-${releaseID}-synthetic-qualification-${runID}-1.json`,
        import.meta.url,
      ),
    );
    assert.equal(createHash("sha256").update(bytes).digest("hex"), digest);
    assert.deepEqual(
      verifyReceipt(JSON.parse(bytes), selected, {
        repository: "asabla/dataground",
        path: `.github/workflows/openshell-${releaseID}-qualification.yml`,
        revision,
        runID,
        attempt: "1",
        event: "push",
      }),
      [],
    );
  });
}

function fixture(selected = contract) {
  const collection = representativeEvidence();
  const { id, resources } = collection.run;
  resources.gateway = `dg-canary-gateway-${id}`;
  resources.runtime = `dg-canary-runtime-${id}`;
  for (const check of collection.checks) {
    check.resource.name = resources[check.resource.kind];
  }
  collection.profile = { ...selected.profile };
  return { ...structuredClone(selected.envelope), collection };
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
  const workflow = workflowIdentity(env, contract);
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
  assert.throws(() => workflowIdentity({ ...env, GITHUB_WORKFLOW_REF: "other.yml" }, contract));
});

test("0.1.14 requires exact tools, seven nonempty scans and its own workflow", async () => {
  const report = fixture(current);
  assert.deepEqual(verifyQualification(report, current), []);
  assert.notDeepEqual(verifyQualification(report, contract), []);
  assert.notDeepEqual(verifyQualification(fixture(), current), []);
  assert.notDeepEqual(verifyEvidence(report.collection), []);
  await assert.rejects(qualificationContract("latest"));
  for (const key of ["cliSHA256", "dockerDriverSHA256", "sandboxRuntimeSHA256"]) {
    const changed = fixture(current);
    changed.tools[key] = "0".repeat(64);
    assert.notDeepEqual(verifyQualification(changed, current), []);
  }
  for (const check of report.collection.checks) {
    const changed = fixture(current);
    changed.collection.checks.find((item) => item.surface === check.surface).inspectedBytes = 0;
    assert.notDeepEqual(verifyQualification(changed, current), []);
  }
  const workflow = {
    repository: "asabla/dataground",
    path: current.workflowPath,
    revision: "c".repeat(40),
    runID: "52",
    attempt: "1",
    event: "push",
  };
  assert.deepEqual(verifyReceipt({ qualification: report, workflow }, current, workflow), []);
  assert.notDeepEqual(
    verifyReceipt(
      { qualification: report, workflow: { ...workflow, path: contract.workflowPath } },
      current,
    ),
    [],
  );
});
