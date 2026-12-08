import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";
import { isDeepStrictEqual } from "node:util";

const root = resolve(import.meta.dirname, "..");
const candidatePath = "deploy/openshell/credential-evidence/0.1.12-candidate.json";

// These paths are repository-owned; an untrusted manifest cannot select files to read.
const inputPaths = {
  releaseManifest: "deploy/openshell/local/release.json",
  developmentCompose: "deploy/openshell/local/docker-compose.yml",
  developmentGatewayConfig: "deploy/openshell/local/gateway.toml",
  developmentProviderProfile: "deploy/openshell/local/providers/dataground-codex-chatgpt.yaml",
  denyAllPolicy: "deploy/openshell/local/deny-all.yaml",
  strictPolicy: "deploy/openshell/codex-compatibility/rosetta-runtime-policy.yaml",
};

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
export async function checkCredentialCandidate(candidate) {
  const inputs = {};
  let release;
  for (const [role, path] of Object.entries(inputPaths)) {
    const contents = await readFile(resolve(root, path));
    inputs[role] = { path, sha256: createHash("sha256").update(contents).digest("hex") };
    if (role === "releaseManifest") {
      release = JSON.parse(contents.toString("utf8"));
    }
  }

  if (
    release.version !== "0.1.12" ||
    release.sourceCommit !== "2b9b535669d7348d109ca3193a8114eb30d53435"
  ) {
    return ["credential evidence candidate requires the exact OpenShell 0.1.12 release"];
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

export async function readCredentialCandidate() {
  return JSON.parse(await readFile(resolve(root, candidatePath), "utf8"));
}
