import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { isDeepStrictEqual } from "node:util";
import { pullPublishedImage } from "./check-codex-candidate-publication.mjs";
import { checkReleaseCases } from "./check-openshell-runtime-diagnostic.mjs";
import { qualificationContract, verifyQualification } from "./openshell-qualification.mjs";

const hash = (bytes) => createHash("sha256").update(bytes).digest("hex");
const read = (file) => readFileSync(new URL(`../deploy/openshell/${file}`, import.meta.url));
export const releaseProfileSHA256 =
  "9659f8254d824edb3b08c212b8b8b47b4ee4995b148c66a0f5a957bfdb924145";
// Drift in release-specific pins must block v5 without disabling v1–v4.
const qualification = await qualificationContract("0.1.14").catch(() => null);

// The stock supervisor is an upstream multi-platform image. The operator's
// independent trust pin covers the index and its exact Linux amd64 child.
function checkSupervisor(profile) {
  const index = read("runtime-conformance/0.1.14/supervisor-index.json");
  const manifest = read("runtime-conformance/0.1.14/supervisor-amd64.json");
  const matches = JSON.parse(index).manifests.filter(
    ({ platform }) => platform.os === "linux" && platform.architecture === "amd64",
  );
  if (
    profile.topology.supervisorImage !== `quay.io/ai-openshell/supervisor@sha256:${hash(index)}` ||
    matches.length !== 1 ||
    matches[0].digest !== profile.supervisorManifest ||
    matches[0].size !== manifest.length ||
    `sha256:${hash(manifest)}` !== profile.supervisorManifest ||
    JSON.parse(manifest).config.digest !== profile.supervisorConfig
  )
    throw new Error("OpenShell supervisor index or platform image mismatch.");
}

function checkReleaseProfile() {
  if (!qualification) throw new Error("OpenShell 0.1.14 qualification inputs are unavailable.");
  const profileBytes = read("runtime-0114-profile.json");
  const profile = JSON.parse(profileBytes);
  const gateway = read("credential-evidence/0.1.14-qualification/gateway.toml");
  const { sandboxImage: stock, ...topology } = qualification.profile;
  const { envelope } = qualification;
  if (
    hash(profileBytes) !== releaseProfileSHA256 ||
    !stock ||
    !isDeepStrictEqual(profile.topology, topology) ||
    !isDeepStrictEqual(profile.tools, envelope.tools) ||
    hash(gateway) !== topology.gatewayConfigSHA256 ||
    profile.candidateSHA256 !== envelope.candidateSHA256 ||
    profile.sandboxRuntimeImage !== envelope.sandboxRuntimeImage ||
    profile.runtimePolicySHA256 !== envelope.policySHA256
  )
    throw new Error("OpenShell 0.1.14 release inputs changed.");
  checkSupervisor(profile);
  return { profile, gateway };
}

// A stock scan cannot attest the experimental image. The distinct report
// names the exact signed publication and precedes the owned runtime run.
export function checkReleaseEvidence(statement, trust, diagnostic, scan, expires) {
  const { profile } = checkReleaseProfile();
  if (
    statement.profile !== profile.profile ||
    statement.publication.sourceCommit !== statement.sourceRevision ||
    trust.profileSHA256 !== releaseProfileSHA256 ||
    trust.credentialScanSHA256 !== statement.credentialScanSHA256
  )
    throw new Error("OpenShell 0.1.14 trust or diagnostic mismatch.");
  checkCollectedDiagnostic(
    diagnostic,
    scan,
    statement.publication,
    statement.localImageId,
    statement.credentialScanSHA256,
    expires,
  );
}

export function checkCollectedDiagnostic(
  diagnostic,
  scan,
  publication,
  imageId,
  scanSHA256,
  expires,
) {
  const { profile, gateway } = checkReleaseProfile();
  if (
    diagnostic.profileSHA256 !== releaseProfileSHA256 ||
    diagnostic.credentialScanSHA256 !== scanSHA256 ||
    checkReleaseCases(diagnostic, profile.requiredChecks).length ||
    diagnostic.run.sourceCommit !== publication.sourceCommit
  )
    throw new Error("OpenShell 0.1.14 trust or diagnostic mismatch.");
  const rendered = gateway.toString("utf8").replaceAll("__RUN_ID__", diagnostic.run.id);
  if (
    !isDeepStrictEqual(diagnostic.profile, {
      ...profile.topology,
      sandboxImage: imageId,
      renderedGatewaySHA256: hash(rendered),
      runtimePolicySHA256: profile.runtimePolicySHA256,
      runtimeSchemaCanonicalSHA256: profile.runtimeSchemaCanonicalSHA256,
    })
  )
    throw new Error("OpenShell 0.1.14 runtime profile mismatch.");

  checkCandidateScan(scan, publication);
  const { run } = scan.collection;
  if (
    run.id === diagnostic.run.id ||
    Date.parse(run.finishedAt) >= Date.parse(diagnostic.workspaceSource.startedAt) ||
    expires > Date.parse(run.startedAt) + 86400000
  )
    throw new Error("Candidate scan must be fresh and precede the diagnostic.");
}

export function checkPulledSupervisor(run) {
  const { profile } = checkReleaseProfile();
  const image = profile.topology.supervisorImage;
  const local = pullPublishedImage(image, profile.platform, run);
  if (
    local?.Os !== "linux" ||
    local.Architecture !== "amd64" ||
    !Array.isArray(local.RepoDigests) ||
    !local.RepoDigests.includes(image) ||
    ![profile.supervisorConfig, profile.supervisorManifest, image.split("@")[1]].includes(local.Id)
  )
    throw new Error("Published OpenShell supervisor could not be verified.");
}

export function checkCandidateScan(scan, publication) {
  const { profile } = checkReleaseProfile();
  const contract = {
    envelope: {
      ...qualification.envelope,
      schemaVersion: "dataground.dev.openshell-0114-candidate-scan/v1",
      sourceRevision: publication.sourceCommit,
      profileSHA256: releaseProfileSHA256,
    },
    profile: {
      ...profile.topology,
      sandboxImage: `ghcr.io/asabla/dataground-codex-candidate@${publication.digest}`,
    },
  };
  if (verifyQualification(scan, contract).length)
    throw new Error("Candidate credential scan is invalid.");
}
