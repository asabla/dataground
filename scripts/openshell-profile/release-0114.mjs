import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { isDeepStrictEqual } from "node:util";

import { qualificationContract } from "../openshell-credential-candidate.mjs";

const hash = (bytes) => createHash("sha256").update(bytes).digest("hex");
const read = (file) => readFileSync(new URL(`../../deploy/openshell/${file}`, import.meta.url));
export const releaseProfileSHA256 =
  "9659f8254d824edb3b08c212b8b8b47b4ee4995b148c66a0f5a957bfdb924145";
// Drift in release-specific pins must block v5 without disabling v1–v4.
const qualification = await qualificationContract("0.1.14").catch(() => null);

// The stock supervisor is an upstream multi-platform image. The operator's
// independent trust pin covers the index and its exact Linux amd64 child.
function checkSupervisor(profile, readInput) {
  const index = readInput("runtime-conformance/0.1.14/supervisor-index.json");
  const manifest = readInput("runtime-conformance/0.1.14/supervisor-amd64.json");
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

export function checkReleaseProfile(readInput = read) {
  if (!qualification) throw new Error("OpenShell 0.1.14 qualification inputs are unavailable.");
  const profileBytes = readInput("runtime-0114-profile.json");
  const profile = JSON.parse(profileBytes);
  const gateway = readInput("credential-evidence/0.1.14-qualification/gateway.toml");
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
  checkSupervisor(profile, readInput);
  return { profile, gateway, envelope };
}
