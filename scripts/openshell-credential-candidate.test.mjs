import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { resolve } from "node:path";
import { test } from "node:test";
import {
  checkCredentialCandidate,
  readCredentialCandidate,
} from "./openshell-credential-candidate.mjs";

test("the 0.1.12 candidate binds the checked release inputs without granting eligibility", async () => {
  assert.deepEqual(await checkCredentialCandidate(await readCredentialCandidate()), []);
});

test("credential candidate rejects release drift, changed inputs, and acceptance claims", async () => {
  const original = await readCredentialCandidate();
  const mutations = [
    (candidate) => {
      candidate.openShellVersion = "0.0.86";
    },
    (candidate) => {
      candidate.openShellCommit = "a".repeat(40);
    },
    (candidate) => {
      candidate.runtime.version = "0.0.0";
    },
    (candidate) => {
      candidate.images.sandboxRuntime = candidate.images.workload;
    },
    (candidate) => {
      delete candidate.images.sandboxRuntime;
    },
    (candidate) => {
      candidate.inputs.developmentProviderProfile.sha256 = "0".repeat(64);
    },
    (candidate) => {
      candidate.inputs.strictPolicy.path = candidate.inputs.denyAllPolicy.path;
    },
    (candidate) => {
      delete candidate.inputs.developmentCompose;
    },
    (candidate) => {
      candidate.status = "accepted";
    },
    (candidate) => {
      candidate.productionCertifiable = true;
    },
    (candidate) => {
      candidate.governedWorkerEligible = true;
    },
    (candidate) => {
      candidate.qualification.credentialSource = "real";
    },
    (candidate) => {
      candidate.qualification.requiredChecks.pop();
    },
    (candidate) => {
      candidate.qualification.requiredCleanup.pop();
    },
    (candidate) => {
      candidate.qualification.requiredBeforeAcceptance = [];
    },
    (candidate) => {
      candidate.acceptedEvidence = "legacy-v3.json";
    },
  ];
  for (const mutate of mutations) {
    const candidate = structuredClone(original);
    mutate(candidate);
    assert.notDeepEqual(await checkCredentialCandidate(candidate), []);
  }
});

test("credential candidate rejects malformed top-level values", async () => {
  for (const value of [null, [], "candidate", 12]) {
    assert.notDeepEqual(await checkCredentialCandidate(value), []);
  }
});

test("the 0.0.86 evidence verifier cannot accept the candidate as evidence", () => {
  const result = spawnSync(
    process.execPath,
    [
      resolve(import.meta.dirname, "check-openshell-credential-evidence.mjs"),
      resolve(import.meta.dirname, "../deploy/openshell/credential-evidence/0.1.12-candidate.json"),
    ],
    { encoding: "utf8" },
  );
  assert.equal(result.status, 1);
  assert.match(result.stderr, /required property/);
});
