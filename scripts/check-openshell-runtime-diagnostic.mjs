import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";
import Ajv2020 from "ajv/dist/2020.js";
import addFormats from "ajv-formats";

const root = resolve(import.meta.dirname, "..");
const read = async (name) =>
  JSON.parse(await readFile(resolve(root, "deploy/openshell", name), "utf8"));
const [
  profile,
  evidenceSchema,
  diagnosticSchema,
  policy,
  rosettaSchema,
  rosettaPolicy,
  supervisorSchema,
  gatewayTemplate,
  workspaceSchema,
  ownedWorkspaceSchema,
  questionSchema,
] = await Promise.all([
  read("development-profile.json"),
  read("runtime-conformance-evidence.schema.json"),
  read("runtime-candidate-diagnostic.schema.json"),
  readFile(resolve(root, "deploy/openshell/codex-compatibility/runtime-policy.yaml")),
  read("runtime-rosetta-diagnostic.schema.json"),
  readFile(resolve(root, "deploy/openshell/codex-compatibility/rosetta-runtime-policy.yaml")),
  read("runtime-supervisor-diagnostic.schema.json"),
  readFile(resolve(root, "deploy/openshell/runtime-conformance/gateway.toml"), "utf8"),
  read("runtime-workspace-diagnostic.schema.json"),
  read("runtime-owned-workspace-diagnostic.schema.json"),
  read("runtime-question-diagnostic.schema.json"),
]);
const ajv = new Ajv2020({ strict: true, allErrors: true });
addFormats(ajv);
ajv.addSchema(evidenceSchema);
const validate = ajv.compile(diagnosticSchema);
const validateRosetta = ajv.compile(rosettaSchema);
const validateSupervisor = ajv.compile(supervisorSchema);
const validateWorkspace = ajv.compile(workspaceSchema);
const validateOwnedWorkspace = ajv.compile(ownedWorkspaceSchema);
const validateQuestions = ajv.compile(questionSchema);
const validateRelease = ajv.compile(await read("runtime-0114-diagnostic.schema.json"));
const topology = profile.runtime.conformance.topology;
if (
  createHash("sha256").update(gatewayTemplate).digest("hex") !== topology.gatewayConfigSHA256 ||
  gatewayTemplate.split(profile.artifacts.supervisor).length !== 2
) {
  throw new Error("Checked runtime gateway template does not match its profile.");
}
const expectedProfile = {
  openshellCommit: profile.source.openshell.commit,
  gatewayImage: topology.gatewayImage,
  supervisorImage: profile.artifacts.supervisor,
  runtimeVersion: profile.runtime.version,
  runtimeSchemaCanonicalSHA256: profile.runtime.schemaEvidence.canonicalSHA256,
  gatewayEndpoint: topology.gatewayEndpoint,
  driver: topology.driver,
  composeSHA256: topology.composeSHA256,
  gatewayConfigSHA256: topology.gatewayConfigSHA256,
  runtimePolicySHA256: createHash("sha256").update(policy).digest("hex"),
};

// Go emits nanosecond windows; Date.parse alone loses sub-millisecond order.
function nanoseconds(value) {
  const match = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?Z$/.exec(value);
  if (!match) return null;
  const milliseconds = Date.parse(`${match[1]}Z`);
  if (!Number.isFinite(milliseconds)) return null;
  return BigInt(milliseconds) * 1000000n + BigInt((match[2] ?? "").padEnd(9, "0"));
}

export function verifyDiagnostic(
  value,
  { sourceCommit, candidateImage, supervisorImage, workspaceSource, workspaceExport, questions },
) {
  if (
    !/^[a-f0-9]{40}$/.test(sourceCommit ?? "") ||
    !/^sha256:[a-f0-9]{64}$/.test(candidateImage ?? "")
  ) {
    return ["exact source commit and local candidate image are required"];
  }
  const questioning = value?.schemaVersion === "dataground.dev.openshell-runtime-diagnostic/v8";
  if (questions !== undefined && questions !== questioning)
    return ["question diagnostic selection does not match"];
  const exported =
    questioning || value?.schemaVersion === "dataground.dev.openshell-runtime-diagnostic/v7";
  if (workspaceExport !== undefined && workspaceExport !== exported)
    return ["workspace export diagnostic selection does not match"];
  const workspace =
    exported || value?.schemaVersion === "dataground.dev.openshell-runtime-diagnostic/v6";
  if (workspaceSource !== undefined && workspaceSource !== workspace) {
    return ["workspace source diagnostic selection does not match"];
  }
  const supervisor =
    workspace || value?.schemaVersion === "dataground.dev.openshell-runtime-diagnostic/v5";
  if (
    supervisor
      ? !/^sha256:[a-f0-9]{64}$/.test(supervisorImage ?? "")
      : supervisorImage !== undefined
  ) {
    return ["the exact supervisor image is required only for a strict diagnostic"];
  }
  const rosetta =
    supervisor || value?.schemaVersion === "dataground.dev.openshell-runtime-diagnostic/v4";
  if (
    !(
      questioning
        ? validateQuestions
        : exported
          ? validateOwnedWorkspace
          : workspace
            ? validateWorkspace
            : supervisor
              ? validateSupervisor
              : rosetta
                ? validateRosetta
                : validate
    )(value)
  )
    return ["record does not match the closed candidate diagnostic schema"];
  const failures = [];
  if (
    value.run.sourceCommit !== sourceCommit ||
    value.profile.sandboxImage !== candidateImage ||
    Object.entries({
      ...expectedProfile,
      runtimePolicySHA256: createHash("sha256")
        .update(rosetta ? rosettaPolicy : policy)
        .digest("hex"),
      ...(supervisor
        ? {
            supervisorImage,
            gatewayConfigSHA256: createHash("sha256")
              .update(gatewayTemplate.replace(profile.artifacts.supervisor, supervisorImage))
              .digest("hex"),
          }
        : {}),
    }).some(([key, expected]) => value.profile[key] !== expected)
  ) {
    failures.push("diagnostic does not match the expected source, image and checked profile");
  }
  return failures.concat(
    checkCases(value, profile.runtime.conformance.requiredChecks, {
      workspace,
      exported,
      questioning,
    }),
  );
}

// The release verifier supplies the independently pinned topology and checks
// the separate scan. Keep the older CLI and diagnostic selectors closed to v9.
export function checkReleaseCases(value, required) {
  if (!validateRelease(value)) return ["invalid OpenShell 0.1.14 diagnostic"];
  return checkCases(value, required, {
    workspace: true,
    exported: true,
    questioning: false,
    gatewayPrefix: "dg-canary-gateway-",
  });
}

function checkCases(
  value,
  required,
  { workspace, exported, questioning, gatewayPrefix = "dg-runtime-gateway-" },
) {
  const failures = [];
  if (
    JSON.stringify(value.checks.map((check) => check.name)) !== JSON.stringify(required) ||
    new Set(value.checks.map((check) => check.observationCommitment)).size !== required.length
  ) {
    failures.push(
      "diagnostic cases or observation commitments are incomplete, reordered or repeated",
    );
  }
  const started = nanoseconds(value.run.startedAt);
  const finished = nanoseconds(value.run.finishedAt);
  if (workspace) {
    const begin = nanoseconds(value.workspaceSource.startedAt);
    const end = nanoseconds(value.workspaceSource.finishedAt);
    if (
      value.workspaceSource.runId !== value.run.id ||
      begin === null ||
      end === null ||
      started === null ||
      end <= begin ||
      end > started ||
      end - begin > 60000000000n
    ) {
      failures.push(
        "workspace source evidence does not match the run or bounded preparation window",
      );
    }
  }
  if (questioning) {
    const proof = value.questions;
    const begin = nanoseconds(proof.startedAt),
      end = nanoseconds(proof.finishedAt);
    const sourceEnd = nanoseconds(value.workspaceSource.finishedAt);
    if (
      proof.runId !== value.run.id ||
      begin === null ||
      end === null ||
      sourceEnd === null ||
      started === null ||
      end <= begin ||
      end - begin > 360000000000n ||
      begin < sourceEnd ||
      end > started
    )
      failures.push("question evidence does not match the run or bounded preparation window");
  }
  if (exported) {
    const proof = value.workspaceExport;
    const begin = nanoseconds(proof.startedAt),
      end = nanoseconds(proof.finishedAt);
    const artifact = value.checks.find((check) => check.name === "artifact-export");
    const caseStart = artifact ? nanoseconds(artifact.startedAt) : null;
    const caseEnd = artifact ? nanoseconds(artifact.finishedAt) : null;
    if (
      proof.runId !== value.run.id ||
      proof.changes.baseArchiveDigest !== value.workspaceSource.archiveDigest ||
      begin === null ||
      end === null ||
      caseStart === null ||
      caseEnd === null ||
      end <= begin ||
      end - begin > 120000000000n ||
      begin < caseStart ||
      end > caseEnd
    )
      failures.push("workspace export evidence does not match the run or artifact case window");
  }
  let previous = started;
  if (started === null || finished === null || finished <= started) {
    failures.push("diagnostic run window is invalid");
  } else {
    for (const check of value.checks) {
      const begin = nanoseconds(check.startedAt);
      const end = nanoseconds(check.finishedAt);
      if (begin === null || end === null || begin < previous || end <= begin || end > finished) {
        failures.push("diagnostic case windows are invalid or overlap");
        break;
      }
      previous = end;
    }
  }
  const prefixes = {
    gateway: gatewayPrefix,
    sandbox: "dg-runtime-sandbox-",
    provider: "dg-runtime-provider-",
    runtime: "dg-runtime-session-",
    workspace: "dg-runtime-",
  };
  if (
    Object.entries(prefixes).some(
      ([kind, prefix]) => value.run.resources[kind] !== prefix + value.run.id,
    ) ||
    value.cleanup.sandbox.name !== value.run.resources.sandbox ||
    value.cleanup.providerBinding.name !== value.run.resources.provider ||
    value.cleanup.workspace.name !== value.run.resources.workspace
  ) {
    failures.push("diagnostic resources and cleanup do not match the run");
  }
  return failures;
}

if (import.meta.main) {
  const [file, sourceFlag, sourceCommit, imageFlag, candidateImage, ...extra] =
    process.argv.slice(2);
  if (
    !file ||
    sourceFlag !== "--source-commit" ||
    imageFlag !== "--candidate-image" ||
    (extra.length !== 0 && (extra.length !== 2 || extra[0] !== "--supervisor-candidate-image"))
  ) {
    console.error(
      "usage: node scripts/check-openshell-runtime-diagnostic.mjs <record.json> --source-commit <sha> --candidate-image sha256:<id> [--supervisor-candidate-image sha256:<id>]",
    );
    process.exitCode = 2;
  } else {
    try {
      const bytes = await readFile(file);
      if (bytes.length > 64 << 10) throw new Error("oversized diagnostic");
      const failures = verifyDiagnostic(JSON.parse(bytes.toString("utf8")), {
        sourceCommit,
        candidateImage,
        supervisorImage: extra[1],
      });
      if (failures.length) {
        console.error(failures.join("\n"));
        process.exitCode = 1;
      } else {
        console.log(
          "Local candidate diagnostic is valid; it is not release-certification evidence.",
        );
      }
    } catch {
      console.error("Diagnostic input could not be read or validated.");
      process.exitCode = 1;
    }
  }
}
