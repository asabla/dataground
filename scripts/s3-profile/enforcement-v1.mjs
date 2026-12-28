import { isDeepStrictEqual } from "node:util";

export function checkStorageCandidateV1(profile, fail) {
  if (
    profile.schemaVersion !== "dataground.dev.s3-enforcement-profile/v1" ||
    profile.status !== "development-candidate" ||
    profile.productionCertifiable !== false
  ) {
    fail("the enforcement-object backend profile must remain a non-production candidate");
  }

  const backend = profile.backend ?? {};
  if (
    backend.name !== "SeaweedFS" ||
    backend.version !== "4.40" ||
    backend.sourceCommit !== "875cd1f67ea25e8965a4f5ba1e6aaf501ba6b6fa" ||
    backend.license !== "Apache-2.0" ||
    backend.image !==
      "chrislusf/seaweedfs@sha256:52194fba4fecd0083c842158b3a902ba6e04a63619b2b0efcd08007bdb6a4602"
  ) {
    fail("the SeaweedFS candidate identity is not pinned exactly");
  }

  const expectedPlatforms = ["linux/386", "linux/amd64", "linux/arm/v7", "linux/arm64"];
  if (
    !Array.isArray(backend.platforms) ||
    !isDeepStrictEqual([...backend.platforms].sort(), expectedPlatforms)
  ) {
    fail("the candidate multi-architecture image evidence is incomplete");
  }

  const requiredCases = [
    "missing-read",
    "create-read",
    "immutable-rewrite",
    "concurrent-create",
    "finalizer-lost-ack",
    "finalizer-catalog-retry",
    "finalizer-conflict",
  ];
  if (
    profile.conformance?.reportSchema !== "dataground.s3-enforcement-conformance/v1" ||
    profile.conformance?.concurrentWriters !== 8 ||
    profile.conformance?.ciRequired !== true ||
    JSON.stringify(profile.conformance?.requiredCases) !== JSON.stringify(requiredCases)
  ) {
    fail("the enforcement-object conformance contract is incomplete");
  }
}

export function checkStorageTopologyV1(profile, compose, fail) {
  const backend = profile.backend ?? {};
  if (
    profile.topology?.endpoint !== "http://127.0.0.1:8333" ||
    profile.topology?.bucket !== "dataground-conformance" ||
    profile.topology?.authentication !== "anonymous development access" ||
    profile.topology?.persistent !== false ||
    profile.topology?.restartPersistentVolume !== true ||
    JSON.stringify(profile.topology?.entrypointCapabilities) !==
      JSON.stringify(["CHOWN", "SETGID", "SETUID"])
  ) {
    fail("the candidate must remain disposable, loopback-only and non-authenticated");
  }

  if (!Array.isArray(profile.blockers) || profile.blockers.length < 6) {
    fail("production blockers are not explicit");
  }

  if (
    !compose.includes(backend.image) ||
    !compose.includes('"127.0.0.1:8333:8333"') ||
    !compose.includes("mem_limit: 512m") ||
    !compose.includes("pids_limit: 256") ||
    !compose.includes("cap_drop:\n      - ALL") ||
    !compose.includes("cap_add:\n      - CHOWN\n      - SETGID\n      - SETUID") ||
    !compose.includes("seaweedfs-conformance-data:/data") ||
    !compose.includes("volumes:\n  seaweedfs-conformance-data:") ||
    compose.includes("tmpfs:") ||
    compose.includes("AWS_ACCESS_KEY_ID") ||
    compose.includes("AWS_SECRET_ACCESS_KEY")
  ) {
    fail("Docker Compose does not match the pinned candidate profile");
  }
}
