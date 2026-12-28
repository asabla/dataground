import { createHash } from "node:crypto";
import { open, readFile, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { isDeepStrictEqual } from "node:util";

import { verifyCollection } from "./check-openshell-credential-evidence.mjs";
import { candidatePath, checkCredentialCandidate } from "./openshell-credential-candidate.mjs";

const root = resolve(import.meta.dirname, "..");
const topology = "deploy/openshell/credential-evidence/0.1.12-qualification";
const candidateSHA256 = "c2217b1aa2d68e527e0c541c65f84b1b89918e3d5a8fa5fdef3c3ac683527bb6";
const releaseSchema = "dataground.dev.openshell-0112-synthetic-qualification/v2";
const workflowPath = ".github/workflows/openshell-0112-qualification.yml";
const maxReportBytes = 64 * 1024;
const sha256 = (contents) => createHash("sha256").update(contents).digest("hex");

export async function qualificationContract() {
  const [input, compose, gateway] = await Promise.all([
    readFile(resolve(root, candidatePath("0.1.12"))),
    readFile(resolve(root, topology, "docker-compose.yml")),
    readFile(resolve(root, topology, "gateway.toml")),
  ]);
  if (sha256(input) !== candidateSHA256) {
    throw new Error("OpenShell qualification candidate digest mismatch.");
  }
  const candidate = JSON.parse(input);
  if ((await checkCredentialCandidate(candidate, "0.1.12")).length !== 0) {
    throw new Error("OpenShell qualification candidate inputs mismatch.");
  }
  return {
    envelope: {
      schemaVersion: releaseSchema,
      openShellVersion: candidate.openShellVersion,
      credentialSource: "synthetic-only",
      candidateSHA256,
      sandboxRuntimeImage: candidate.images.sandboxRuntime,
      policySHA256: candidate.inputs.strictPolicy.sha256,
      gatewayCleanup: "removed",
    },
    profile: {
      openshellCommit: candidate.openShellCommit,
      gatewayImage: candidate.images.gateway,
      supervisorImage: candidate.images.supervisor,
      sandboxImage: candidate.images.workload,
      providerProfileSourceSHA256: candidate.inputs.developmentProviderProfile.sha256,
      runtimeVersion: candidate.runtime.version,
      gatewayEndpoint: "http://127.0.0.1:8080",
      driver: "docker",
      composeSHA256: sha256(compose),
      gatewayConfigSHA256: sha256(gateway),
    },
  };
}

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export function verifyQualification(report, contract) {
  if (!isObject(report)) return ["qualification must be an object"];
  const { collection, ...envelope } = report;
  if (!isDeepStrictEqual(envelope, contract.envelope)) {
    return ["qualification does not match the closed release-specific envelope"];
  }
  const failures = verifyCollection(collection, contract.profile);
  if (failures.length > 0) return failures;
  if (
    !collection.checks.some((check) => check.surface === "sandbox-logs" && check.inspectedBytes > 0)
  ) {
    return ["qualification requires nonempty sandbox logs"];
  }
  const { id, resources } = collection.run;
  if (
    resources.gateway !== `dg-canary-gateway-${id}` ||
    resources.runtime !== `dg-canary-runtime-${id}`
  ) {
    return ["gateway and runtime must be derived from the qualification run"];
  }
  return [];
}

export function workflowIdentity(env) {
  if (env.GITHUB_WORKFLOW_REF !== `${env.GITHUB_REPOSITORY}/${workflowPath}@${env.GITHUB_REF}`) {
    throw new Error("Qualification can only be recorded by the dedicated workflow.");
  }
  return {
    repository: env.GITHUB_REPOSITORY,
    path: workflowPath,
    revision: env.GITHUB_SHA,
    runID: env.GITHUB_RUN_ID,
    attempt: env.GITHUB_RUN_ATTEMPT,
    event: env.GITHUB_EVENT_NAME,
  };
}

export function verifyReceipt(receipt, contract, expectedWorkflow) {
  if (!isObject(receipt) || Object.keys(receipt).length !== 2 || !isObject(receipt.workflow)) {
    return ["qualification receipt requires a report and workflow identity"];
  }
  const { repository, path, revision, runID, attempt, event } = receipt.workflow;
  if (
    Object.keys(receipt.workflow).length !== 6 ||
    typeof repository !== "string" ||
    !/^[\w.-]+\/[\w.-]+$/.test(repository) ||
    path !== workflowPath ||
    typeof revision !== "string" ||
    !/^[a-f0-9]{40}$/.test(revision) ||
    typeof runID !== "string" ||
    !/^[1-9][0-9]*$/.test(runID) ||
    typeof attempt !== "string" ||
    !/^[1-9][0-9]*$/.test(attempt) ||
    !["pull_request", "push", "workflow_dispatch"].includes(event) ||
    (expectedWorkflow && !isDeepStrictEqual(receipt.workflow, expectedWorkflow))
  ) {
    return ["qualification receipt has invalid workflow identity"];
  }
  return verifyQualification(receipt.qualification, contract);
}

async function readReport(path) {
  const file = await open(path, "r");
  try {
    const { bytesRead, buffer } = await file.read({
      buffer: Buffer.alloc(maxReportBytes + 1),
    });
    if (bytesRead > maxReportBytes) throw new Error("Qualification input is too large.");
    return JSON.parse(buffer.subarray(0, bytesRead));
  } finally {
    await file.close();
  }
}

async function main([command, input, output, ...extras]) {
  const contract = await qualificationContract();
  if (extras.length || !input || (command === "--record" ? !output : output)) {
    throw new Error(
      "Expected --report <report>, --check <receipt>, or --record <report> <receipt>.",
    );
  }
  const report = await readReport(input);
  let failures;
  if (command === "--report") {
    failures = verifyQualification(report, contract);
  } else if (command === "--check") {
    failures = verifyReceipt(report, contract);
  } else if (command === "--record") {
    const workflow = workflowIdentity(process.env);
    const receipt = { qualification: report, workflow };
    failures = verifyReceipt(receipt, contract, workflow);
    if (failures.length === 0) {
      await writeFile(output, `${JSON.stringify(receipt, null, 2)}\n`, { flag: "wx", mode: 0o600 });
    }
  } else {
    throw new Error("Unsupported qualification verifier mode.");
  }
  if (failures.length > 0) {
    throw new Error(failures.join("\n"));
  }
  console.log("OpenShell 0.1.12 synthetic qualification is valid.");
}

if (import.meta.main) {
  try {
    await main(process.argv.slice(2));
  } catch {
    console.error("OpenShell 0.1.12 qualification verification failed.");
    process.exitCode = 1;
  }
}
