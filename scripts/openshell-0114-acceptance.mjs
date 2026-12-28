import { createHash } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import { pullPublishedImage } from "./check-codex-candidate-publication.mjs";
import { checkReleaseCases } from "./check-openshell-runtime-diagnostic.mjs";
import { checkReleaseProfile, releaseProfileSHA256 } from "./openshell-profile/release-0114.mjs";
import { verifyQualification } from "./openshell-qualification.mjs";

export { releaseProfileSHA256 };

const hash = (bytes) => createHash("sha256").update(bytes).digest("hex");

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
  const { profile, envelope } = checkReleaseProfile();
  const contract = {
    envelope: {
      ...envelope,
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
