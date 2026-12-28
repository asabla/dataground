import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";
import { isDeepStrictEqual } from "node:util";

const root = resolve(import.meta.dirname, "..");
// Allow only reviewed releases before constructing paths. The selected pins
// apply to both the archived qualification and the active smoke receipt.
const releases = new Map([
  [
    "0.1.12",
    Object.freeze({
      sourceCommit: "2b9b535669d7348d109ca3193a8114eb30d53435",
      requireAllSamples: false,
      workflowPath: ".github/workflows/openshell-0112-qualification.yml",
      candidateSHA256: "c2217b1aa2d68e527e0c541c65f84b1b89918e3d5a8fa5fdef3c3ac683527bb6",
      schemaVersion: "dataground.dev.openshell-0112-synthetic-qualification/v2",
    }),
  ],
  [
    "0.1.14",
    Object.freeze({
      sourceCommit: "7cccb5afd881b06427c0aa0f053f8e429befd348",
      requireAllSamples: true,
      workflowPath: ".github/workflows/openshell-0114-qualification.yml",
      candidateSHA256: "7ce65f9f9ea393c35bb08a6c3ca76d8f99dd2f6ed2cef068af74f09478401000",
      schemaVersion: "dataground.dev.openshell-0114-synthetic-qualification/v1",
      tools: Object.freeze({
        cliSHA256: "e8f0b6ad0b4fce6d484ef7b9e9e731d41c2618168ea4a24f9599eea6a32f9d73",
        dockerDriverSHA256: "85e2cf8816ab508a3069326bab5f161d7686426e9908a05824485170d5304d86",
        sandboxRuntimeSHA256: "a44a2b63388450e544ac3e9bb261fb4d4aec3250e6570d789a4fb5724dd10516",
      }),
    }),
  ],
]);

export function qualificationRelease(version) {
  const release = releases.get(version);
  if (!release) throw new Error("unknown OpenShell qualification candidate");
  return release;
}

export function candidatePath(version) {
  qualificationRelease(version);
  return `deploy/openshell/credential-evidence/${version}-candidate.json`;
}

// These paths are repository-owned; an untrusted manifest cannot select files to read.
const activeSmokePaths = {
  releaseManifest: "deploy/openshell/local/release.json",
  developmentCompose: "deploy/openshell/local/docker-compose.yml",
  developmentGatewayConfig: "deploy/openshell/local/gateway.toml",
  developmentProviderProfile: "deploy/openshell/local/providers/dataground-codex-chatgpt.yaml",
  denyAllPolicy: "deploy/openshell/local/deny-all.yaml",
  strictPolicy: "deploy/openshell/codex-compatibility/rosetta-runtime-policy.yaml",
};

function smokePaths(release) {
  if (!release.tools) return activeSmokePaths;
  return { ...activeSmokePaths, dockerDriverBuild: "deploy/openshell/local/Dockerfile" };
}

const digest = (contents) => createHash("sha256").update(contents).digest("hex");

const requiredChecks = [
  "sandbox-process",
  "sandbox-environment",
  "sandbox-filesystem",
  "provider-arguments",
  "gateway-logs",
  "sandbox-logs",
  "runtime-errors",
];

// This checker validates a candidate's inputs only. It never accepts a credential
// evidence record, changes the accepted v3 profile, or grants runtime eligibility.
export async function checkCredentialCandidate(candidate, version, repositoryRoot = root) {
  const selected = releases.get(version);
  if (!selected) return ["unknown OpenShell qualification candidate"];
  const snapshot = `deploy/openshell/credential-evidence/${version}-inputs`;
  const inputs = {};
  let release;
  for (const [role, activePath] of Object.entries(smokePaths(selected))) {
    const path = activePath.replace("deploy/openshell", snapshot);
    const contents = await readFile(resolve(repositoryRoot, path));
    inputs[role] = { path, sha256: digest(contents) };
    if (role === "releaseManifest") {
      release = JSON.parse(contents.toString("utf8"));
    }
  }

  if (release.version !== version || release.sourceCommit !== selected.sourceCommit) {
    return [`credential evidence candidate requires the exact OpenShell ${version} release`];
  }

  const expected = {
    schemaVersion: "dataground.dev.openshell-credential-evidence-candidate/v1",
    status: "pending-live-evidence",
    productionCertifiable: false,
    governedWorkerEligible: false,
    openShellVersion: release.version,
    openShellCommit: release.sourceCommit,
    runtime: { name: "codex", version: "0.117.0" },
    images: release.images,
    inputs,
    qualification: {
      credentialSource: "synthetic-only",
      requiredChecks,
      requiredCleanup: ["sandbox", "provider", "workspace", "gateway"],
      requiredBeforeAcceptance: [
        "dedicated-run-owned-topology",
        "release-specific-verifier",
        "complete-live-coverage",
        "confirmed-cleanup",
        "reviewed-evidence-provenance",
      ],
    },
  };

  if (candidate === null || typeof candidate !== "object" || Array.isArray(candidate)) {
    return ["credential evidence candidate must be an object"];
  }

  const failures = [];
  for (const [field, value] of Object.entries(expected)) {
    if (!isDeepStrictEqual(candidate[field], value)) {
      failures.push(`credential evidence candidate does not match checked ${field}`);
    }
  }
  if (Object.keys(candidate).some((field) => !Object.hasOwn(expected, field))) {
    failures.push("credential evidence candidate contains unexpected fields");
  }
  return failures;
}

async function inspectCandidate(version, repositoryRoot) {
  const release = qualificationRelease(version);
  const bytes = await readFile(resolve(repositoryRoot, candidatePath(version)));
  if (digest(bytes) !== release.candidateSHA256) {
    return { failures: ["OpenShell qualification candidate digest mismatch."] };
  }
  const candidate = JSON.parse(bytes);
  const failures = await checkCredentialCandidate(candidate, version, repositoryRoot);
  return { candidate, failures };
}

export async function readCredentialCandidate(version, repositoryRoot = root) {
  const { candidate, failures } = await inspectCandidate(version, repositoryRoot);
  if (failures.length) throw new Error(failures.join("\n"));
  return candidate;
}

export async function checkCredentialCandidates() {
  const failures = [];
  for (const version of releases.keys()) {
    const result = await inspectCandidate(version, root);
    failures.push(...result.failures);
  }
  return failures;
}

// A smoke receipt for this candidate must describe the active files that ran.
export async function candidateForActiveSmoke(repositoryRoot = root) {
  const { version } = JSON.parse(
    await readFile(resolve(repositoryRoot, activeSmokePaths.releaseManifest), "utf8"),
  );
  const selected = releases.get(version);
  if (!selected) return undefined;
  const candidate = await readCredentialCandidate(version, repositoryRoot);
  for (const [role, path] of Object.entries(smokePaths(selected))) {
    const actual = digest(await readFile(resolve(repositoryRoot, path)));
    if (actual !== candidate.inputs[role].sha256) {
      throw new Error(`local release smoke input does not match the candidate: ${role}`);
    }
  }
  return candidate;
}

export async function qualificationContract(version) {
  const { candidateSHA256, schemaVersion, workflowPath, tools } = qualificationRelease(version);
  const topology = `deploy/openshell/credential-evidence/${version}-qualification`;
  const [candidate, compose, gateway] = await Promise.all([
    readCredentialCandidate(version),
    readFile(resolve(root, topology, "docker-compose.yml")),
    readFile(resolve(root, topology, "gateway.toml")),
  ]);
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
      composeSHA256: digest(compose),
      gatewayConfigSHA256: digest(gateway),
    },
  };
}
