import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

import { checkConformanceWorkflow } from "./s3-profile/ci-conformance.mjs";
import { checkStorageCandidateV1, checkStorageTopologyV1 } from "./s3-profile/enforcement-v1.mjs";
import { checkPostgresTopology } from "./s3-profile/postgres-topology.mjs";
import {
  checkRecoveryContractV1,
  checkRecoveryImplementationV1,
} from "./s3-profile/recovery-v1.mjs";

const root = resolve(import.meta.dirname, "..");
const profile = JSON.parse(
  await readFile(resolve(root, "deploy/storage/enforcement-conformance-profile.json"), "utf8"),
);
const compose = await readFile(resolve(root, "deploy/storage/seaweedfs-conformance.yml"), "utf8");

function fail(message) {
  throw new Error(message);
}

checkStorageCandidateV1(profile, fail);
checkRecoveryContractV1(profile, fail);
await checkRecoveryImplementationV1(root, fail);
checkStorageTopologyV1(profile, compose, fail);
await checkPostgresTopology(root, compose, fail);
await checkConformanceWorkflow(root, fail);

console.log("S3 enforcement-object development profile is internally consistent.");
