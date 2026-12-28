import { readFile } from "node:fs/promises";
import { resolve } from "node:path";
import { checkCredentialCandidates } from "./openshell-credential-candidate.mjs";
import { checkCredentialCanaryV3 } from "./openshell-profile/credential-canary-v3.mjs";
import {
  checkCredentialEvidenceV3,
  checkCredentialTopologyV3,
  checkCredentialWorkflowV3,
} from "./openshell-profile/credential-evidence-v3.mjs";
import {
  checkDevelopmentClaimsV1,
  checkDevelopmentProfileV1,
} from "./openshell-profile/development-v1.mjs";
import { checkLocalRelease } from "./openshell-profile/local-release.mjs";
import { checkReleaseProfile } from "./openshell-profile/release-0114.mjs";
import { checkRuntimeEvidenceV2 } from "./openshell-profile/runtime-evidence-v2.mjs";

const root = resolve(import.meta.dirname, "..");
const profile = JSON.parse(
  await readFile(resolve(root, "deploy/openshell/development-profile.json"), "utf8"),
);
const packageJSON = JSON.parse(await readFile(resolve(root, "package.json"), "utf8"));
const failures = await checkCredentialCandidates();
const fail = (message) => failures.push(message);

await checkDevelopmentProfileV1(root, profile, fail);
await checkCredentialEvidenceV3(root, profile, fail);
await checkCredentialCanaryV3(root, profile, fail);
await checkCredentialTopologyV3(root, profile, fail);
await checkLocalRelease(root, packageJSON, fail);
// The live scan always uses the published checkout. Verify the proposed
// revision separately so that changes here cannot hide behind an older scan.
try {
  checkReleaseProfile();
} catch (error) {
  fail(error.message);
}
checkDevelopmentClaimsV1(profile, fail);
await checkRuntimeEvidenceV2(root, profile, packageJSON, fail);
await checkCredentialWorkflowV3(root, fail);

if (failures.length > 0) {
  console.error(failures.map((message) => `- ${message}`).join("\n"));
  process.exitCode = 1;
} else {
  console.log("OpenShell development profile is internally consistent.");
}
