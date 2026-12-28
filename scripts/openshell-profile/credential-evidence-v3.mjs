import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

export async function checkCredentialEvidenceV3(root, profile, fail) {
  const credentialEvidenceContract = profile.providerProfileEvidence?.contract;
  if (
    credentialEvidenceContract?.schema !==
      "deploy/openshell/credential-non-exposure-evidence.schema.json" ||
    credentialEvidenceContract?.schemaVersion !==
      "dataground.dev.openshell-credential-non-exposure-evidence/v3" ||
    credentialEvidenceContract?.verifier !==
      "pnpm openshell:credential-evidence:check <evidence.json>" ||
    JSON.stringify(Object.keys(credentialEvidenceContract?.verifierIdentity ?? {}).sort()) !==
      JSON.stringify(["name", "version"]) ||
    credentialEvidenceContract?.verifierIdentity?.name !== "dataground-openshell-canary" ||
    credentialEvidenceContract?.verifierIdentity?.version !== "3.0.0" ||
    credentialEvidenceContract?.status !==
      "coverage-qualified v3 evidence incorporated and verified"
  ) {
    fail("the credential non-exposure evidence contract is missing or unblocked");
  }
  const credentialEvidenceSchema = JSON.parse(
    await readFile(
      resolve(root, "deploy/openshell/credential-non-exposure-evidence.schema.json"),
      "utf8",
    ),
  );
  const evidenceRunProperties = credentialEvidenceSchema?.properties?.run?.properties;
  const evidenceCheckSchema = credentialEvidenceSchema?.properties?.checks?.items;
  if (
    credentialEvidenceSchema?.properties?.schemaVersion?.const !==
      credentialEvidenceContract?.schemaVersion ||
    !credentialEvidenceSchema?.properties?.profile?.required?.includes("composeSHA256") ||
    !credentialEvidenceSchema?.properties?.profile?.required?.includes("gatewayConfigSHA256") ||
    credentialEvidenceSchema?.properties?.profile?.properties?.composeSHA256?.$ref !==
      "#/$defs/sha256" ||
    credentialEvidenceSchema?.properties?.profile?.properties?.gatewayConfigSHA256?.$ref !==
      "#/$defs/sha256" ||
    evidenceRunProperties?.id?.pattern !== "^[a-f0-9]{32}$" ||
    !evidenceCheckSchema?.required?.includes("inputCommitment") ||
    evidenceCheckSchema?.properties?.inputCommitment?.pattern !== "^sha256:[a-f0-9]{64}$" ||
    JSON.stringify(Object.keys(evidenceRunProperties?.resources?.properties ?? {}).sort()) !==
      JSON.stringify(["gateway", "provider", "runtime", "sandbox", "workspace"]) ||
    evidenceRunProperties?.resources?.properties?.workspace?.$ref !== "#/$defs/workspaceName" ||
    credentialEvidenceSchema?.$defs?.workspaceName?.pattern !== "^dg-canary-[a-f0-9]{32}$" ||
    credentialEvidenceSchema?.properties?.cleanup?.properties?.sandbox?.$ref !==
      "#/$defs/cleanupReceipt" ||
    evidenceRunProperties?.resources?.properties?.provider?.$ref !== "#/$defs/providerName" ||
    credentialEvidenceSchema?.$defs?.providerName?.pattern !==
      "^dg-canary-provider-[a-f0-9]{32}$" ||
    credentialEvidenceSchema?.properties?.cleanup?.properties?.providerBinding?.$ref !==
      "#/$defs/providerCleanupReceipt" ||
    credentialEvidenceSchema?.$defs?.providerCleanupReceipt?.properties?.name?.$ref !==
      "#/$defs/providerName" ||
    credentialEvidenceSchema?.properties?.cleanup?.properties?.workspace?.$ref !==
      "#/$defs/workspaceCleanupReceipt" ||
    credentialEvidenceSchema?.$defs?.workspaceCleanupReceipt?.properties?.name?.$ref !==
      "#/$defs/workspaceName" ||
    evidenceRunProperties?.startedAt?.format !== "date-time" ||
    evidenceRunProperties?.startedAt?.pattern !== "Z$" ||
    evidenceRunProperties?.finishedAt?.format !== "date-time" ||
    evidenceRunProperties?.finishedAt?.pattern !== "Z$" ||
    evidenceRunProperties?.verifier?.properties?.name?.const !==
      credentialEvidenceContract?.verifierIdentity?.name ||
    evidenceRunProperties?.verifier?.properties?.version?.const !==
      credentialEvidenceContract?.verifierIdentity?.version
  ) {
    fail("the credential evidence schema does not match the verifier identity contract");
  }

  const acceptedCredentialEvidence = credentialEvidenceContract?.acceptedEvidence;
  const acceptedCredentialEvidenceKeys = [
    "artifactArchiveDigest",
    "artifactID",
    "file",
    "headCommit",
    "runID",
    "sha256",
    "workflow",
    "workflowRunID",
  ];
  if (
    JSON.stringify(Object.keys(acceptedCredentialEvidence ?? {}).sort()) !==
      JSON.stringify(acceptedCredentialEvidenceKeys) ||
    acceptedCredentialEvidence?.file !==
      "deploy/openshell/evidence/openshell-credential-non-exposure-v3.json" ||
    !/^[a-f0-9]{64}$/.test(acceptedCredentialEvidence?.sha256 ?? "") ||
    !/^[a-f0-9]{32}$/.test(acceptedCredentialEvidence?.runID ?? "") ||
    acceptedCredentialEvidence?.workflow !==
      ".github/workflows/openshell-credential-evidence.yml" ||
    !Number.isSafeInteger(acceptedCredentialEvidence?.workflowRunID) ||
    !/^[a-f0-9]{40}$/.test(acceptedCredentialEvidence?.headCommit ?? "") ||
    !Number.isSafeInteger(acceptedCredentialEvidence?.artifactID) ||
    !/^sha256:[a-f0-9]{64}$/.test(acceptedCredentialEvidence?.artifactArchiveDigest ?? "")
  ) {
    fail("the accepted credential evidence provenance is incomplete");
  }

  let acceptedCredentialEvidenceBytes;
  let acceptedCredentialEvidenceRecord;
  try {
    acceptedCredentialEvidenceBytes = await readFile(
      resolve(root, acceptedCredentialEvidence?.file ?? ""),
    );
    acceptedCredentialEvidenceRecord = JSON.parse(acceptedCredentialEvidenceBytes);
  } catch {
    fail("the accepted credential evidence record is unavailable or malformed");
  }
  if (
    acceptedCredentialEvidenceBytes &&
    createHash("sha256").update(acceptedCredentialEvidenceBytes).digest("hex") !==
      acceptedCredentialEvidence?.sha256
  ) {
    fail("the accepted credential evidence record does not match its recorded digest");
  }
  if (
    acceptedCredentialEvidenceRecord &&
    (acceptedCredentialEvidenceRecord.schemaVersion !== credentialEvidenceContract?.schemaVersion ||
      acceptedCredentialEvidenceRecord.run?.id !== acceptedCredentialEvidence?.runID ||
      JSON.stringify(acceptedCredentialEvidenceRecord.run?.verifier) !==
        JSON.stringify(credentialEvidenceContract?.verifierIdentity) ||
      acceptedCredentialEvidenceRecord.result !== "passed" ||
      acceptedCredentialEvidenceRecord.profile?.openshellCommit !==
        profile.source.openshell.commit ||
      acceptedCredentialEvidenceRecord.profile?.gatewayImage !== profile.artifacts.gateway ||
      acceptedCredentialEvidenceRecord.profile?.supervisorImage !== profile.artifacts.supervisor ||
      acceptedCredentialEvidenceRecord.profile?.sandboxImage !== profile.artifacts.sandbox ||
      acceptedCredentialEvidenceRecord.profile?.providerProfileSourceSHA256 !==
        profile.providerProfileEvidence.codex.sha256 ||
      acceptedCredentialEvidenceRecord.profile?.runtimeVersion !== profile.runtime.version ||
      acceptedCredentialEvidenceRecord.profile?.gatewayEndpoint !==
        profile.topology.gatewayEndpoint ||
      acceptedCredentialEvidenceRecord.profile?.driver !== profile.topology.driver ||
      acceptedCredentialEvidenceRecord.profile?.composeSHA256 !== profile.topology.composeSHA256 ||
      acceptedCredentialEvidenceRecord.profile?.gatewayConfigSHA256 !==
        profile.topology.gatewayConfigSHA256)
  ) {
    fail("the accepted credential evidence record is not bound to the checked profile");
  }
}

export async function checkCredentialTopologyV3(root, profile, fail) {
  const compose = await readFile(resolve(root, "deploy/openshell/docker-compose.yml"), "utf8");
  const gatewayConfig = await readFile(resolve(root, "deploy/openshell/gateway.toml"), "utf8");
  if (
    createHash("sha256").update(compose).digest("hex") !== profile.topology.composeSHA256 ||
    createHash("sha256").update(gatewayConfig).digest("hex") !==
      profile.topology.gatewayConfigSHA256
  ) {
    fail("the Docker topology does not match its recorded content digests");
  }
  if (
    !compose.includes(profile.artifacts.gateway) ||
    !compose.includes("network_mode: host") ||
    !compose.includes('command: ["--config", "/etc/openshell/gateway.toml"]')
  ) {
    fail("Docker Compose does not match the pinned loopback gateway profile");
  }
  if (
    !compose.includes(
      `dataground.dev/credential-evidence-run: "\${DATAGROUND_CREDENTIAL_EVIDENCE_RUN_ID:-}"`,
    ) ||
    !compose.includes(
      `dataground.dev/credential-evidence-gateway: "\${DATAGROUND_CREDENTIAL_EVIDENCE_GATEWAY:-}"`,
    ) ||
    !compose.includes(
      `dataground.dev/credential-evidence-provider: "\${DATAGROUND_CREDENTIAL_EVIDENCE_PROVIDER:-}"`,
    )
  ) {
    fail("Docker Compose is missing the exact run-bound credential evidence labels");
  }
  if (
    !gatewayConfig.includes(profile.artifacts.supervisor) ||
    !gatewayConfig.includes(profile.artifacts.sandbox) ||
    !gatewayConfig.includes('bind_address = "127.0.0.1:8080"') ||
    !gatewayConfig.includes('health_bind_address = "127.0.0.1:8081"') ||
    !gatewayConfig.includes("[openshell.gateway.auth]") ||
    !gatewayConfig.includes("allow_unauthenticated_users = true") ||
    !gatewayConfig.includes("[openshell.gateway.gateway_jwt]") ||
    !gatewayConfig.includes(
      'signing_key_path = "/run/dataground-credential-evidence/gateway-jwt/signing.pem"',
    ) ||
    !gatewayConfig.includes(
      'public_key_path = "/run/dataground-credential-evidence/gateway-jwt/public.pem"',
    ) ||
    !gatewayConfig.includes('kid_path = "/run/dataground-credential-evidence/gateway-jwt/kid"') ||
    !gatewayConfig.includes('gateway_id = "dataground-credential-evidence"') ||
    !gatewayConfig.includes("ttl_secs = 0")
  ) {
    fail("gateway configuration does not match the pinned supervisor and sandbox images");
  }
  if (
    !compose.includes(`source: "\${DATAGROUND_CREDENTIAL_EVIDENCE_STATE_PATH:?required}"`) ||
    !compose.includes(`target: "\${DATAGROUND_CREDENTIAL_EVIDENCE_STATE_PATH:?required}"`) ||
    !compose.includes(`source: "\${DATAGROUND_CREDENTIAL_EVIDENCE_JWT_PATH:?required}"`) ||
    !compose.includes("target: /run/dataground-credential-evidence/gateway-jwt") ||
    !compose.includes(
      `user: "\${DATAGROUND_CREDENTIAL_EVIDENCE_UID:?required}:\${DATAGROUND_CREDENTIAL_EVIDENCE_GID:?required}"`,
    ) ||
    !compose.includes(`- "\${DATAGROUND_CREDENTIAL_EVIDENCE_DOCKER_GID:?required}"`) ||
    compose.includes('"127.0.0.1:8080:8080"') ||
    compose.includes('"127.0.0.1:8081:8081"') ||
    compose.includes("gateway-state:/var/lib/openshell") ||
    compose.includes("volumes:\n  gateway-state:")
  ) {
    fail("the credential evidence gateway must use exact run-owned same-path bind state");
  }
  if (
    compose.includes(":latest") ||
    gatewayConfig.includes(":latest") ||
    gatewayConfig.includes("enable_bind_mounts = true")
  ) {
    fail("mutable images or unsafe sandbox bind mounts are present in the local topology");
  }
}

export async function checkCredentialWorkflowV3(root, fail) {
  const credentialEvidenceWorkflow = await readFile(
    resolve(root, ".github/workflows/openshell-credential-evidence.yml"),
    "utf8",
  );
  const expectedCredentialEvidenceWorkflowBindings = [
    "runs-on: ubuntu-24.04",
    "permissions:\n  contents: read",
    "OPENSHELL_VERSION: v0.0.86",
    "OPENSHELL_PACKAGE: openshell_0.0.86-1_amd64.deb",
    "OPENSHELL_PACKAGE_SHA256: 3e757ca2f1e855d6e3bcc328fbd69e0441a9a6d01dfe14902f525185dd55ada4",
    "NVIDIA/OpenShell/releases/download/$OPENSHELL_VERSION",
    "sha256sum --check --strict -",
    'dpkg-deb --extract "$package" "$cli_root"',
    "OPENSHELL_CLI=%s",
    '--openshell-binary "$OPENSHELL_CLI"',
    "go run ./cmd/dataground-openshell-canary",
    "pnpm openshell:credential-evidence:check",
    "if: always()",
    "--filter label=com.docker.compose.project",
    '--filter "ancestor=$image"',
    ".dataground-policy-workspace.lock",
    "actions/upload-artifact@ea165f8d65b6e75b540449e92b4886f43607fa02",
    "if-no-files-found: error",
    "if: success()",
  ];
  const cleanupStep = credentialEvidenceWorkflow.indexOf(
    "- name: Require complete resource removal",
  );
  const uploadStep = credentialEvidenceWorkflow.indexOf("- name: Upload verified evidence");
  if (
    expectedCredentialEvidenceWorkflowBindings.some(
      (binding) => !credentialEvidenceWorkflow.includes(binding),
    ) ||
    credentialEvidenceWorkflow.includes("pull_request_target:") ||
    credentialEvidenceWorkflow.includes("contents: write") ||
    credentialEvidenceWorkflow.includes("secrets:") ||
    credentialEvidenceWorkflow.includes("install.sh") ||
    credentialEvidenceWorkflow.includes("apt-get") ||
    credentialEvidenceWorkflow.includes("systemctl") ||
    credentialEvidenceWorkflow.includes("gateway add") ||
    cleanupStep < 0 ||
    uploadStep < 0 ||
    cleanupStep > uploadStep
  ) {
    fail("the live credential evidence workflow is missing or unsafe");
  }
}
