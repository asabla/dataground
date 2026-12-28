import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

export async function checkDevelopmentProfileV1(root, profile, fail) {
  const digestPattern = /@sha256:[a-f0-9]{64}$/;

  if (profile.schemaVersion !== "dataground.dev.openshell-profile/v1") {
    fail("unexpected development profile schema version");
  }
  if (profile.status !== "blocked" || profile.productionCertifiable !== false) {
    fail("the development profile must remain production-blocked and non-certifiable");
  }
  if (
    profile.source?.rosetta?.candidateCommit !== "320158f1e4a4eea378d82c1527f4a7af5fb9855b" ||
    profile.source?.rosetta?.declaredCompilerVersion !== "1.0.0" ||
    profile.source?.rosetta?.catalogVersion !== "rosetta/v1" ||
    profile.source?.rosetta?.openShellTargetContract !== "rosetta/openshell-policy-v1" ||
    !profile.source?.rosetta?.releaseStatus?.includes("tagged and certified release required")
  ) {
    fail("the Rosetta candidate contract evidence is missing or no longer blocked");
  }
  if (
    profile.topology?.driver !== "docker" ||
    profile.topology?.gatewayEndpoint !== "http://127.0.0.1:8080" ||
    profile.topology?.healthEndpoint !== "http://127.0.0.1:8081/readyz" ||
    profile.topology?.gatewayState !==
      "unique run-derived same-path bind directory removed before evidence release" ||
    profile.topology?.gatewayAuthentication !==
      "fresh run-scoped Ed25519 signing keys mounted read-only and removed with the frozen topology" ||
    profile.topology?.gatewayUserAuthentication !==
      "unauthenticated CLI calls accepted only on the dedicated loopback plaintext gateway; sandbox supervisors require run-scoped JWTs" ||
    profile.topology?.gatewayNetwork !==
      "gateway container shares the Docker host network namespace so the driver-owned sandbox bridge listener is host-reachable while control and health remain loopback-only"
  ) {
    fail("the initial topology must remain the loopback Docker profile");
  }
  for (const [name, reference] of Object.entries(profile.artifacts ?? {})) {
    if (typeof reference !== "string" || !digestPattern.test(reference)) {
      fail(`${name} is not pinned to an OCI sha256 digest`);
    }
  }
  if (profile.enforcement?.mode !== "deny-all") {
    fail("the checked-in enforcement fixture must remain deny-all");
  }

  const fixturePath = resolve(root, profile.enforcement.fixture);
  const fixture = await readFile(fixturePath);
  const actualFixtureDigest = createHash("sha256").update(fixture).digest("hex");
  if (actualFixtureDigest !== profile.enforcement.sha256) {
    fail("the enforcement fixture does not match its recorded upstream digest");
  }
  if (profile.runtime?.nativeInterface !== "app-server JSONL over stdio") {
    fail("the first Codex integration must use the native app-server stdio interface");
  }
}

export function checkDevelopmentClaimsV1(profile, fail) {
  if (
    profile.runtime?.schemaEvidence?.file !== "codex_app_server_protocol.v2.schemas.json" ||
    !/^[a-f0-9]{64}$/.test(profile.runtime?.schemaEvidence?.canonicalSHA256 ?? "") ||
    !profile.runtime?.schemaEvidence?.canonicalization
  ) {
    fail("the pinned Codex schema must have canonical, reproducible evidence");
  }

  const expectedRemainingBlockers = [
    "Capture, verify, and incorporate complete Docker-hosted OpenShell and Codex runtime conformance evidence for the pinned development profile.",
    "Publish and certify a tagged Rosetta v1 build, authenticated transport profile, stable error taxonomy, compatibility policy, and signed conformance fixtures before production materialization.",
  ];
  if (
    profile.providerProfileEvidence?.codex?.status !==
      "credential non-exposure certified for the pinned development profile" ||
    profile.capabilities?.credentialNonExposure !== "certified for pinned development profile" ||
    profile.capabilities?.realSandboxInvocation !==
      "v2 evidence producer, immutable execution creator, private credential source, runtime provider binding, Docker topology, live case backend, scenario driver, OpenShell provider probes, Codex runtime probes, closed composition harness, and checked launcher and workflow defined; live execution and certification blocked" ||
    JSON.stringify(profile.blockers) !== JSON.stringify(expectedRemainingBlockers)
  ) {
    fail("the accepted credential evidence claim or remaining blockers are inconsistent");
  }
}
