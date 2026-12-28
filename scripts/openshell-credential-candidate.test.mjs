import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { appendFile, readFile, rm, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { test } from "node:test";
import {
  candidateForActiveSmoke,
  candidatePath,
  checkCredentialCandidate,
  qualificationRelease,
  readCredentialCandidate,
} from "./openshell-credential-candidate.mjs";

import { qualificationFixture } from "./openshell-qualification-test-fixture.mjs";

test("the 0.1.12 candidate binds the checked release inputs without granting eligibility", async () => {
  assert.deepEqual(
    await checkCredentialCandidate(await readCredentialCandidate("0.1.12"), "0.1.12"),
    [],
  );
});

test("the active 0.1.14 release cannot substitute the 0.1.12 candidate", async () => {
  const current = await readCredentialCandidate("0.1.14");
  assert.deepEqual(await candidateForActiveSmoke(), current);
  assert.notDeepEqual(await checkCredentialCandidate(current, "0.1.12"), []);
  assert.notDeepEqual(
    await checkCredentialCandidate(await readCredentialCandidate("0.1.12"), "0.1.14"),
    [],
  );
  await assert.rejects(readCredentialCandidate("../local"), /unknown OpenShell/u);
});

test("credential candidate rejects release drift, changed inputs, and acceptance claims", async () => {
  const original = await readCredentialCandidate("0.1.12");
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
    assert.notDeepEqual(await checkCredentialCandidate(candidate, "0.1.12"), []);
  }
});

test("advancing local development leaves the archived candidate verifiable", async (t) => {
  const { repositoryRoot, clean } = await qualificationFixture();
  t.after(clean);
  const candidate = await readCredentialCandidate("0.1.12", repositoryRoot);
  assert.deepEqual(await candidateForActiveSmoke(repositoryRoot), candidate);

  const active = resolve(repositoryRoot, "deploy/openshell/local/release.json");
  const release = JSON.parse(await readFile(active, "utf8"));
  release.version = "0.1.13";
  await writeFile(active, JSON.stringify(release));
  assert.deepEqual(await checkCredentialCandidate(candidate, "0.1.12", repositoryRoot), []);
  assert.equal(await candidateForActiveSmoke(repositoryRoot), undefined);

  const archived = resolve(repositoryRoot, candidate.inputs.developmentCompose.path);
  await appendFile(archived, "\n# fixture drift\n");
  assert.match(
    (await checkCredentialCandidate(candidate, "0.1.12", repositoryRoot)).join(" "),
    /checked inputs/u,
  );
  await rm(archived);
  await assert.rejects(checkCredentialCandidate(candidate, "0.1.12", repositoryRoot), {
    code: "ENOENT",
  });
});

test("0.1.14 smoke receipts require exact active bytes for the candidate release", async (t) => {
  const { repositoryRoot, clean } = await qualificationFixture("0.1.14");
  t.after(clean);
  await appendFile(
    resolve(repositoryRoot, "deploy/openshell/local/gateway.toml"),
    "\n# fixture drift\n",
  );
  await assert.rejects(candidateForActiveSmoke(repositoryRoot), /developmentGatewayConfig/u);
});

test("0.1.14 receipts reject a changed Docker driver build", async (t) => {
  const { repositoryRoot, clean } = await qualificationFixture("0.1.14");
  t.after(clean);
  await appendFile(resolve(repositoryRoot, "deploy/openshell/local/Dockerfile"), "\n# drift\n");
  await assert.rejects(candidateForActiveSmoke(repositoryRoot), /dockerDriverBuild/u);
});

test("credential candidate rejects malformed top-level values", async () => {
  for (const value of [null, [], "candidate", 12]) {
    assert.notDeepEqual(await checkCredentialCandidate(value, "0.1.12"), []);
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

test("release selection never falls back or exposes mutable pins", () => {
  for (const version of ["latest", "../0.1.14", "v0.1.14", null, ["0.1.14"]]) {
    assert.throws(() => qualificationRelease(version), /unknown OpenShell/u);
  }
  const current = qualificationRelease("0.1.14");
  assert.throws(() => {
    current.requireAllSamples = false;
  }, TypeError);
  assert.throws(() => {
    current.tools.cliSHA256 = "0".repeat(64);
  }, TypeError);
  assert.equal(qualificationRelease("0.1.12").tools, undefined);
});

for (const version of ["0.1.12", "0.1.14"]) {
  test(`smoke and qualification reject byte drift in the ${version} candidate`, async (t) => {
    const { repositoryRoot, clean } = await qualificationFixture(version);
    t.after(clean);
    await appendFile(resolve(repositoryRoot, candidatePath(version)), "\n");
    await assert.rejects(readCredentialCandidate(version, repositoryRoot), /digest mismatch/u);
    await assert.rejects(candidateForActiveSmoke(repositoryRoot), /digest mismatch/u);
  });
}
