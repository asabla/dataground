import assert from "node:assert/strict";
import { copyFile, mkdir, mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, resolve } from "node:path";
import { test } from "node:test";

import { checkCredentialEvidenceV3 } from "./openshell-profile/credential-evidence-v3.mjs";
import { checkDevelopmentProfileV1 } from "./openshell-profile/development-v1.mjs";
import { checkStorageCandidateV1 } from "./s3-profile/enforcement-v1.mjs";
import { checkRecoveryContractV1 } from "./s3-profile/recovery-v1.mjs";

const root = resolve(import.meta.dirname, "..");
const load = async (path) => JSON.parse(await readFile(resolve(root, path), "utf8"));
const openShellProfile = () => load("deploy/openshell/development-profile.json");
const storageProfile = () => load("deploy/storage/enforcement-conformance-profile.json");

test("historical credential v3 checks preserve the record identity and exact digest", async () => {
  const profile = await openShellProfile();
  const failures = [];
  const fail = (message) => failures.push(message);
  await checkCredentialEvidenceV3(root, profile, fail);
  assert.deepEqual(failures, []);

  profile.providerProfileEvidence.contract.acceptedEvidence.sha256 = "0".repeat(64);
  await checkCredentialEvidenceV3(root, profile, fail);
  assert.deepEqual(failures, [
    "the accepted credential evidence record does not match its recorded digest",
  ]);
});

test("missing historical evidence retains its precise diagnostic", async (t) => {
  const profile = await openShellProfile();
  const scratch = await mkdtemp(resolve(tmpdir(), "dg-profile-"));
  t.after(() => rm(scratch, { recursive: true, force: true }));
  const schema = profile.providerProfileEvidence.contract.schema;
  const localSchema = resolve(scratch, schema);
  await mkdir(dirname(localSchema), { recursive: true });
  await copyFile(resolve(root, schema), localSchema);

  const failures = [];
  await checkCredentialEvidenceV3(scratch, profile, (message) => failures.push(message));
  assert.deepEqual(failures, [
    "the accepted credential evidence record is unavailable or malformed",
  ]);
});

test("development and storage validators reject changed contract generations", async () => {
  const openShell = await openShellProfile();
  openShell.schemaVersion = "dataground.dev.openshell-profile/v2";
  const failures = [];
  await checkDevelopmentProfileV1(root, openShell, (message) => failures.push(message));
  assert.deepEqual(failures, ["unexpected development profile schema version"]);

  const storage = await storageProfile();
  const fail = (message) => {
    throw new Error(message);
  };
  assert.doesNotThrow(() => checkStorageCandidateV1(storage, fail));
  assert.doesNotThrow(() => checkRecoveryContractV1(storage, fail));
  storage.recoveryConformance.reportSchema = "dataground.enforcement-recovery-conformance/v2";
  assert.throws(() => checkRecoveryContractV1(storage, fail), /recovery contract is incomplete/u);
  storage.schemaVersion = "dataground.dev.s3-enforcement-profile/v2";
  assert.throws(() => checkStorageCandidateV1(storage, fail), /non-production candidate/u);
});
