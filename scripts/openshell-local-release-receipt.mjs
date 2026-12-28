import { createHash } from "node:crypto";
import { readFile, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import {
  candidateForActiveSmoke,
  qualificationRelease,
} from "./openshell-credential-candidate.mjs";

const root = resolve(import.meta.dirname, "..");
const workflowPath = ".github/workflows/openshell-local-release.yml";
const testPath = "scripts/openshell-local-release-test.sh";

async function digestFile(repositoryRoot, path) {
  return createHash("sha256")
    .update(await readFile(resolve(repositoryRoot, path)))
    .digest("hex");
}

function validRun(run) {
  return (
    run &&
    /^[a-f0-9]{40}$/u.test(run.sourceRevision) &&
    typeof run.sourceRevision === "string" &&
    typeof run.runID === "string" &&
    /^[1-9][0-9]{0,19}$/u.test(run.runID) &&
    typeof run.attempt === "string" &&
    /^[1-9][0-9]{0,9}$/u.test(run.attempt) &&
    ["pull_request", "push"].includes(run.event)
  );
}

// A receipt is metadata for the existing smoke test, not independent proof of
// its execution. Reviewers must obtain the run identity and outcome separately.
export async function createReleaseReceipt(run, repositoryRoot = root) {
  if (!validRun(run)) {
    throw new Error("invalid local release workflow identity");
  }
  const candidate = await candidateForActiveSmoke(repositoryRoot);
  if (!candidate) throw new Error("active smoke release has no matching qualification candidate");

  return {
    schemaVersion: "dataground.dev.openshell-local-release-smoke-receipt/v1",
    scope: "loopback-development-smoke",
    release: candidate.openShellVersion,
    candidateSHA256: qualificationRelease(candidate.openShellVersion).candidateSHA256,
    workflowSHA256: await digestFile(repositoryRoot, workflowPath),
    testSHA256: await digestFile(repositoryRoot, testPath),
    sourceRevision: run.sourceRevision,
    runID: run.runID,
    attempt: run.attempt,
    event: run.event,
    credentialSource: "synthetic-only",
    coverage: [
      "local-release-lifecycle",
      "strict-policy-smoke",
      "synthetic-environment-non-exposure",
      "model-free-runtime-lifecycle",
      "local-release-cleanup",
    ],
    credentialEvidenceAccepted: false,
    governedWorkerEligible: false,
    productionCertifiable: false,
  };
}

export function serializeReleaseReceipt(receipt) {
  return `${JSON.stringify(receipt, null, 2)}\n`;
}

export async function verifyReleaseReceipt(bytes, expectedRun, repositoryRoot = root) {
  // Exact bytes also reject extra fields, duplicate JSON keys, and malformed JSON.
  const expected = serializeReleaseReceipt(await createReleaseReceipt(expectedRun, repositoryRoot));
  if (!Buffer.from(expected).equals(bytes)) {
    throw new Error(
      "local release receipt does not match the checked inputs and workflow identity",
    );
  }
}

function workflowRun(environment) {
  if (
    environment.GITHUB_ACTIONS !== "true" ||
    environment.GITHUB_WORKFLOW !== "OpenShell local release" ||
    environment.GITHUB_JOB !== "local-release"
  ) {
    throw new Error("local release receipt command requires the local-release workflow job");
  }
  return {
    sourceRevision: environment.GITHUB_SHA,
    runID: environment.GITHUB_RUN_ID,
    attempt: environment.GITHUB_RUN_ATTEMPT,
    event: environment.GITHUB_EVENT_NAME,
  };
}

if (import.meta.main) {
  try {
    const [operation, path, ...extra] = process.argv.slice(2);
    if (operation === "candidate-match" && path === undefined) {
      console.log(Boolean(await candidateForActiveSmoke()));
    } else {
      if (!path || extra.length !== 0 || !["write", "check"].includes(operation)) {
        throw new Error(
          "usage: openshell-local-release-receipt.mjs candidate-match|write <receipt.json>|check <receipt.json>",
        );
      }
      const run = workflowRun(process.env);
      if (operation === "write") {
        await writeFile(path, serializeReleaseReceipt(await createReleaseReceipt(run)), {
          flag: "wx",
          mode: 0o600,
        });
      } else {
        await verifyReleaseReceipt(await readFile(path), run);
      }
    }
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
