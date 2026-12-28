import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { isAbsolute, join, normalize } from "node:path";
import {
  readPrivateSnapshot,
  verifyOfflineAttestation,
} from "./check-codex-candidate-attestation.mjs";
import { verifyPublication } from "./check-codex-candidate-publication.mjs";
import { canonicalJSON } from "./local-runtime-acceptance.mjs";
import {
  checkCandidateScan,
  checkCollectedDiagnostic,
  checkPulledSupervisor,
  releaseProfileSHA256,
} from "./openshell-0114-acceptance.mjs";

const candidate = "codex-workspace-export-0114";

export function checkPublication(publication, directory, trustedRootSHA256, run) {
  if (!isAbsolute(directory) || normalize(directory) !== directory)
    throw new Error("Invalid evidence directory.");
  const proof = verifyOfflineAttestation(
    publication,
    {
      manifest: join(directory, "manifest.json"),
      imageConfig: join(directory, "image-config.json"),
      bundle: join(directory, "bundle.jsonl"),
      trustedRoot: join(directory, "trusted-root.jsonl"),
      trustedRootSHA256,
    },
    run,
    candidate,
  );
  const pulled = verifyPublication(publication, run, candidate);
  if (![proof.image.configDigest, proof.imageDigest].includes(pulled.imageId))
    throw new Error("Published candidate identity mismatch.");
  checkPulledSupervisor(run);
  return pulled.imageId;
}

// Only replace a *verified* local image identity. A stock receipt or a
// different scan cannot be relabelled as evidence for this publication.
export function candidateReport(observation, publication, imageId) {
  if (
    observation.schemaVersion !== "dataground.dev.openshell-0114-local-scan/v1" ||
    !/^sha256:[0-9a-f]{64}$/.test(imageId) ||
    observation.collection.profile.sandboxImage !== imageId ||
    Object.hasOwn(observation, "profileSHA256") ||
    Object.hasOwn(observation, "sourceRevision")
  )
    throw new Error("Unexpected local scan.");
  const report = {
    ...observation,
    schemaVersion: "dataground.dev.openshell-0114-candidate-scan/v1",
    sourceRevision: publication.sourceCommit,
    profileSHA256: releaseProfileSHA256,
    collection: {
      ...observation.collection,
      profile: {
        ...observation.collection.profile,
        sandboxImage: `ghcr.io/asabla/dataground-codex-candidate@${publication.digest}`,
      },
    },
  };
  checkCandidateScan(report, publication);
  return canonicalJSON(report);
}

export function diagnosticReport(
  diagnostic,
  scanBytes,
  publication,
  imageId,
  model,
  now = Date.now(),
) {
  const scan = JSON.parse(scanBytes);
  const digest = createHash("sha256").update(scanBytes).digest("hex");
  checkCollectedDiagnostic(diagnostic, scan, publication, imageId, digest, now);
  if (diagnostic.run.model !== model || Date.parse(diagnostic.run.finishedAt) > now)
    throw new Error("Unexpected model or diagnostic window.");
  return canonicalJSON(diagnostic);
}

if (import.meta.main) {
  try {
    const { publication, directory, trustedRootSHA256, observation, imageId, diagnostic, model } =
      JSON.parse(readFileSync(0, "utf8"));
    const git = (...args) =>
      execFileSync("git", args, { encoding: "utf8", timeout: 10000, maxBuffer: 1 << 20 });
    if (
      git("rev-parse", "HEAD").trim() !== publication.sourceCommit ||
      git("status", "--porcelain", "--untracked-files=all") !== ""
    )
      throw new Error("Source revision mismatch.");
    const verified = checkPublication(publication, directory, trustedRootSHA256);
    if (observation === undefined) process.stdout.write(verified);
    else {
      if (imageId !== verified) throw new Error("Image changed during scan.");
      const scan = candidateReport(observation, publication, verified);
      if (diagnostic === undefined) process.stdout.write(scan);
      else {
        if (!readPrivateSnapshot(join(directory, "credential-scan.json"), 64 << 10).equals(scan))
          throw new Error("Scan changed during diagnosis.");
        process.stdout.write(diagnosticReport(diagnostic, scan, publication, verified, model));
      }
    }
  } catch {
    console.error("OpenShell publication or scan verification failed.");
    process.exitCode = 1;
  }
}
