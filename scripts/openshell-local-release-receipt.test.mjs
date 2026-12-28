import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import {
  createReleaseReceipt,
  serializeReleaseReceipt,
  verifyReleaseReceipt,
} from "./openshell-local-release-receipt.mjs";

import { qualificationFixture } from "./openshell-qualification-test-fixture.mjs";

let fixture;
before(async () => {
  fixture = await qualificationFixture();
});
after(async () => fixture?.clean());

const run = {
  sourceRevision: "a".repeat(40),
  runID: "12345678901",
  attempt: "1",
  event: "pull_request",
};
const bytes = (receipt) => Buffer.from(serializeReleaseReceipt(receipt));

test("synthetic receipt binds the exact checked input files and run without certification", async () => {
  const receipt = await createReleaseReceipt(run, fixture.repositoryRoot);
  assert.equal(receipt.release, "0.1.12");
  assert.equal(receipt.credentialEvidenceAccepted, false);
  assert.equal(receipt.governedWorkerEligible, false);
  assert.equal(receipt.productionCertifiable, false);
  await verifyReleaseReceipt(bytes(receipt), run, fixture.repositoryRoot);
});

test("receipt rejects modified identities, coverage, inputs and certification claims", async () => {
  const receipt = await createReleaseReceipt(run, fixture.repositoryRoot);
  for (const changed of [
    { release: "0.0.86" },
    { candidateSHA256: "a".repeat(64) },
    { workflowSHA256: "a".repeat(64) },
    { testSHA256: "a".repeat(64) },
    { sourceRevision: "b".repeat(40) },
    { runID: "12345678902" },
    { attempt: "2" },
    { event: "push" },
    { credentialSource: "real" },
    { coverage: [] },
    { credentialEvidenceAccepted: true },
    { governedWorkerEligible: true },
    { productionCertifiable: true },
    { extra: "unexpected" },
  ]) {
    await assert.rejects(
      verifyReleaseReceipt(bytes({ ...receipt, ...changed }), run, fixture.repositoryRoot),
    );
  }
  await assert.rejects(
    verifyReleaseReceipt(Buffer.from(JSON.stringify(receipt)), run, fixture.repositoryRoot),
  );
  await assert.rejects(verifyReleaseReceipt(Buffer.from("not JSON"), run, fixture.repositoryRoot));
  await assert.rejects(
    verifyReleaseReceipt(bytes(receipt), { ...run, attempt: "2" }, fixture.repositoryRoot),
  );
});

test("receipt requires a valid source revision, run identifier, attempt and event", async () => {
  for (const changed of [
    { sourceRevision: null },
    { sourceRevision: "A".repeat(40) },
    { runID: 12345678901 },
    { runID: "0" },
    { attempt: "01" },
    { event: "workflow_dispatch" },
  ]) {
    await assert.rejects(createReleaseReceipt({ ...run, ...changed }, fixture.repositoryRoot));
  }
});
