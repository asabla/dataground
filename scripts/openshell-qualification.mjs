import { createHash } from "node:crypto";
import { open, readFile, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { isDeepStrictEqual } from "node:util";

import { verifyCollection } from "./check-openshell-credential-evidence.mjs";
import { candidatePath, checkCredentialCandidate } from "./openshell-credential-candidate.mjs";

const root = resolve(import.meta.dirname, "..");
const releases = new Map([
  [
    "0.1.12",
    {
      workflowPath: ".github/workflows/openshell-0112-qualification.yml",
      candidateSHA256: "c2217b1aa2d68e527e0c541c65f84b1b89918e3d5a8fa5fdef3c3ac683527bb6",
      schemaVersion: "dataground.dev.openshell-0112-synthetic-qualification/v2",
    },
  ],
  [
    "0.1.14",
    {
      workflowPath: ".github/workflows/openshell-0114-qualification.yml",
      candidateSHA256: "7ce65f9f9ea393c35bb08a6c3ca76d8f99dd2f6ed2cef068af74f09478401000",
      schemaVersion: "dataground.dev.openshell-0114-synthetic-qualification/v1",
      tools: {
        cliSHA256: "e8f0b6ad0b4fce6d484ef7b9e9e731d41c2618168ea4a24f9599eea6a32f9d73",
        dockerDriverSHA256: "85e2cf8816ab508a3069326bab5f161d7686426e9908a05824485170d5304d86",
        sandboxRuntimeSHA256: "a44a2b63388450e544ac3e9bb261fb4d4aec3250e6570d789a4fb5724dd10516",
      },
    },
  ],
]);
const maxReportBytes = 64 * 1024;
const sha256 = (contents) => createHash("sha256").update(contents).digest("hex");

export async function qualificationContract(version) {
  const release = releases.get(version);
  if (!release) throw new Error("Unsupported qualification release.");
  const { candidateSHA256, schemaVersion, workflowPath, tools } = release;
  const topology = `deploy/openshell/credential-evidence/${version}-qualification`;
  const [input, compose, gateway] = await Promise.all([
    readFile(resolve(root, candidatePath(version))),
    readFile(resolve(root, topology, "docker-compose.yml")),
    readFile(resolve(root, topology, "gateway.toml")),
  ]);
  if (sha256(input) !== candidateSHA256) {
    throw new Error("OpenShell qualification candidate digest mismatch.");
  }
  const candidate = JSON.parse(input);
  if ((await checkCredentialCandidate(candidate, version)).length !== 0) {
    throw new Error("OpenShell qualification candidate inputs mismatch.");
  }
  return {
    workflowPath,
    envelope: {
      schemaVersion,
      ...(tools && { tools: { ...tools } }),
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
  if (
    contract.envelope.openShellVersion === "0.1.14" &&
    collection.checks.some((check) => check.inspectedBytes < 1)
  ) {
    return ["0.1.14 qualification requires nonempty scans on all seven surfaces"];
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

export function workflowIdentity(env, { workflowPath }) {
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
    path !== contract.workflowPath ||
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

async function main(version, [command, input, output, ...extras]) {
  const contract = await qualificationContract(version);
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
    const workflow = workflowIdentity(process.env, contract);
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
  console.log(`OpenShell ${version} synthetic qualification is valid.`);
}

export async function runQualificationCLI(version) {
  try {
    await main(version, process.argv.slice(2));
  } catch {
    console.error(`OpenShell ${version} qualification verification failed.`);
    process.exitCode = 1;
  }
}
