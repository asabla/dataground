import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

export async function checkRuntimeEvidenceV2(root, profile, packageJSON, fail) {
  const expectedRuntimeChecks = [
    "gateway-ready",
    "sandbox-ready",
    "initialize",
    "turn-success",
    "turn-failure",
    "event-normalization",
    "interrupt",
    "cancellation",
    "command-approval",
    "file-change-approval",
    "artifact-export",
    "sandbox-teardown",
  ];
  const expectedRuntimeClassifications = {
    text: "supported",
    "item-activity": "supported",
    interrupt: "supported",
    cancellation: "supported",
    failure: "supported",
    "command-approval": "supported",
    "file-change-approval": "supported",
    question: "unsupported",
    "permission-escalation": "unsupported",
    "rich-item-delta": "unsupported",
    usage: "unsupported",
    resume: "unsupported",
    steer: "unsupported",
    "artifact-export": "supported",
    "runtime-artifact-events": "unsupported",
  };
  const expectedRuntimeReasonCodes = {
    question: "ADAPTER_UNSUPPORTED",
    "permission-escalation": "ADAPTER_UNSUPPORTED",
    "rich-item-delta": "ADAPTER_UNSUPPORTED",
    usage: "NATIVE_PROTOCOL_UNCERTIFIED",
    resume: "DURABLE_INTERACTION_UNIMPLEMENTED",
    steer: "DURABLE_INTERACTION_UNIMPLEMENTED",
    "runtime-artifact-events": "NATIVE_PROTOCOL_UNCERTIFIED",
  };
  const expectedRuntimeResourceNames = {
    gateway: "dg-runtime-gateway-<runID>",
    sandbox: "dg-runtime-sandbox-<runID>",
    provider: "dg-runtime-provider-<runID>",
    runtime: "dg-runtime-session-<runID>",
    workspace: "dg-runtime-<runID>",
  };
  const expectedRuntimeProvenance = {
    workflow: ".github/workflows/openshell-runtime-conformance.yml",
    artifactName: "openshell-runtime-conformance",
  };
  const runtimeConformance = profile.runtime?.conformance;
  const expectedRuntimeWorkflow = {
    path: ".github/workflows/openshell-runtime-conformance.yml",
    trust:
      "trusted main push or explicit main dispatch through the openshell-runtime-conformance environment",
    permissions: "contents read only",
    credentials:
      "four environment-scoped Codex secrets materialized once as owner-only files and absent from the launcher step environment",
    execution:
      "checksum-verified pinned OpenShell CLI with exact source commit and workflow-run provenance",
    verification:
      "checked runtime verifier, exact workflow provenance, and independent credential, workspace, container, and volume residue rejection",
    artifact: "openshell-runtime-conformance uploaded only after complete cleanup",
  };
  if (JSON.stringify(runtimeConformance?.workflow) !== JSON.stringify(expectedRuntimeWorkflow)) {
    fail("the runtime conformance workflow contract is missing or inconsistent");
  }
  const runtimeEvidenceSchema = JSON.parse(
    await readFile(resolve(root, runtimeConformance?.schema ?? ""), "utf8"),
  );
  const runtimeProvenanceSchema = runtimeEvidenceSchema?.properties?.run?.properties?.provenance;
  const runtimeProducer = runtimeConformance?.producer;
  const runtimeEvidenceSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/evidence.go"),
    "utf8",
  );
  const runtimeEvidenceProfileSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/profile.go"),
    "utf8",
  );
  const runtimeLiveCaseSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/live.go"),
    "utf8",
  );
  const runtimeScenarioSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/scenario.go"),
    "utf8",
  );
  const runtimeOpenShellProbeSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/provider_probes.go"),
    "utf8",
  );
  const runtimeCodexProbeSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/runtime_probes.go"),
    "utf8",
  );
  const runtimeHarnessSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/harness.go"),
    "utf8",
  );
  const runtimeExecutionCreatorSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/execution_creator.go"),
    "utf8",
  );
  const runtimeCredentialSourceSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/credential_source.go"),
    "utf8",
  );
  const runtimeCredentialSourceUnixSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/credential_source_unix.go"),
    "utf8",
  );
  const runtimeProviderSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/provider_binding.go"),
    "utf8",
  );
  const runtimeProviderContractSource = await readFile(
    resolve(root, "internal/execution/provider_bindings.go"),
    "utf8",
  );
  const runtimeProviderOpenShellSource = await readFile(
    resolve(root, "internal/execution/openshell/provider_binding_runtime.go"),
    "utf8",
  );
  const runtimeDockerTopologySource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/docker_topology.go"),
    "utf8",
  );
  const runtimeLauncherSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/launcher.go"),
    "utf8",
  );
  const runtimeLauncherWorkspaceSource = await readFile(
    resolve(root, "internal/execution/runtimeevidence/launcher_workspace.go"),
    "utf8",
  );
  const runtimeLauncherCommandSource = await readFile(
    resolve(root, "cmd/dataground-openshell-runtime-conformance/main.go"),
    "utf8",
  );
  const providerBindingCreateSource = await readFile(
    resolve(root, "internal/execution/openshell/provider_binding_create.go"),
    "utf8",
  );
  const runtimeDockerTopology = runtimeConformance?.topology;
  const runtimeDockerCompose = await readFile(
    resolve(root, runtimeDockerTopology?.composeFile ?? ""),
  );
  const runtimeGatewayConfig = await readFile(
    resolve(root, runtimeDockerTopology?.gatewayConfigFile ?? ""),
  );
  const runtimeDockerComposeSHA256 = createHash("sha256")
    .update(runtimeDockerCompose)
    .digest("hex");
  const runtimeGatewayConfigSHA256 = createHash("sha256")
    .update(runtimeGatewayConfig)
    .digest("hex");
  const runtimeScenarioDriver = runtimeProducer?.scenarioDriver;
  const runtimeOpenShellProviderProbes = runtimeProducer?.openShellProviderProbes;
  const runtimeCodexRuntimeProbes = runtimeProducer?.codexRuntimeProbes;
  const runtimeHarness = runtimeProducer?.harness;
  const runtimeExecutionCreator = runtimeProducer?.executionCreator;
  const runtimeCredentialSource = runtimeProducer?.runtimeCredentialSource;
  const runtimeProvider = runtimeProducer?.runtimeProvider;
  const runtimeLauncher = runtimeProducer?.launcher;
  const runtimeLiveCaseBackend = runtimeProducer?.liveCaseBackend;
  if (
    runtimeConformance?.schema !== "deploy/openshell/runtime-conformance-evidence.schema.json" ||
    runtimeConformance?.schemaVersion !==
      "dataground.dev.openshell-runtime-conformance-evidence/v2" ||
    runtimeConformance?.verifier !== "pnpm openshell:runtime-evidence:check <evidence.json>" ||
    runtimeConformance?.verifierIdentity?.name !== "dataground-openshell-runtime-conformance" ||
    runtimeConformance?.verifierIdentity?.version !== "2.0.0" ||
    JSON.stringify(runtimeConformance?.requiredChecks) !== JSON.stringify(expectedRuntimeChecks) ||
    JSON.stringify(runtimeConformance?.capabilityClassifications) !==
      JSON.stringify(expectedRuntimeClassifications) ||
    JSON.stringify(runtimeConformance?.resourceNames) !==
      JSON.stringify(expectedRuntimeResourceNames) ||
    JSON.stringify(runtimeConformance?.provenance) !== JSON.stringify(expectedRuntimeProvenance) ||
    runtimeConformance?.status !==
      "v2 evidence producer, immutable execution creation, private credential acquisition, runtime Docker topology, concrete probes, closed composition harness, and checked launcher defined; workflow defined; live execution and record required" ||
    runtimeEvidenceSchema?.properties?.schemaVersion?.const !== runtimeConformance.schemaVersion ||
    runtimeEvidenceSchema?.properties?.checks?.minItems !== expectedRuntimeChecks.length ||
    runtimeEvidenceSchema?.properties?.checks?.maxItems !== expectedRuntimeChecks.length ||
    runtimeEvidenceSchema?.properties?.capabilities?.minItems !==
      Object.keys(expectedRuntimeClassifications).length ||
    runtimeEvidenceSchema?.properties?.capabilities?.maxItems !==
      Object.keys(expectedRuntimeClassifications).length ||
    !runtimeEvidenceSchema?.properties?.profile?.required?.includes("credentialEvidenceSHA256") ||
    !runtimeEvidenceSchema?.properties?.run?.required?.includes("provenance") ||
    JSON.stringify(runtimeProvenanceSchema?.required) !==
      JSON.stringify(["sourceCommit", "workflow", "workflowRunID", "artifactName"]) ||
    runtimeProvenanceSchema?.properties?.workflow?.const !== expectedRuntimeProvenance.workflow ||
    runtimeProvenanceSchema?.properties?.artifactName?.const !==
      expectedRuntimeProvenance.artifactName ||
    runtimeEvidenceSchema?.properties?.run?.properties?.verifier?.properties?.name?.const !==
      runtimeConformance.verifierIdentity.name ||
    runtimeEvidenceSchema?.properties?.run?.properties?.verifier?.properties?.version?.const !==
      runtimeConformance.verifierIdentity.version ||
    Object.hasOwn(runtimeProvenanceSchema?.properties ?? {}, "artifactID") ||
    Object.hasOwn(runtimeProvenanceSchema?.properties ?? {}, "artifactArchiveDigest") ||
    runtimeEvidenceSchema?.properties?.result?.const !== "passed"
  ) {
    fail("the runtime conformance evidence contract is missing or inconsistent");
  }
  const runtimeProducerProfileBindings = [
    runtimeConformance.schemaVersion,
    profile.source.openshell.commit,
    profile.artifacts.gateway,
    profile.artifacts.supervisor,
    profile.artifacts.sandbox,
    profile.runtime.version,
    profile.runtime.schemaEvidence.canonicalSHA256,
    profile.providerProfileEvidence.contract.acceptedEvidence.sha256,
    runtimeDockerTopology.gatewayEndpoint,
    runtimeDockerTopology.driver,
    runtimeDockerTopology.composeSHA256,
    runtimeDockerTopology.gatewayConfigSHA256,
    runtimeConformance.verifierIdentity.name,
    runtimeConformance.verifierIdentity.version,
    runtimeConformance.provenance.workflow,
    runtimeConformance.provenance.artifactName,
  ];
  if (
    runtimeDockerTopology?.assembly !== "internal/execution/runtimeevidence.NewDockerTopology" ||
    runtimeDockerTopology?.composeFile !==
      "deploy/openshell/runtime-conformance/docker-compose.yml" ||
    runtimeDockerTopology?.composeSHA256 !== runtimeDockerComposeSHA256 ||
    !runtimeDockerCompose.includes('command: ["--config", "/etc/openshell/gateway.toml"]') ||
    runtimeDockerTopology?.gatewayConfigFile !==
      "deploy/openshell/runtime-conformance/gateway.toml" ||
    runtimeDockerTopology?.gatewayConfigSHA256 !== runtimeGatewayConfigSHA256 ||
    runtimeDockerTopology?.gatewayImage !== profile.artifacts.gateway ||
    runtimeDockerTopology?.gatewayEndpoint !== "http://127.0.0.1:8080" ||
    runtimeDockerTopology?.healthEndpoint !== "http://127.0.0.1:8081/health" ||
    runtimeDockerTopology?.driver !== "docker" ||
    runtimeDockerTopology?.binding !==
      "one run-derived Compose project, digest-pinned gateway image, private frozen topology directory, fresh gateway JWT material, and exact gateway and provider labels" ||
    runtimeDockerTopology?.environment !==
      "allowlisted Docker client variables plus exact run, resource, state, JWT, UID, GID, and Docker GID values; inherited provider credentials forbidden" ||
    runtimeDockerTopology?.lifecycle !==
      "verify source bytes, freeze owner-only inputs, start once, require loopback readiness, and re-observe exact container identity, image, project, and labels" ||
    runtimeDockerTopology?.recovery !==
      "retain cleanup authority after ambiguous start; accept lost down acknowledgement only after exact project container and volume absence" ||
    runtimeDockerTopology?.concurrency !==
      "shared irreversible state across copies; replay and overlap poison startup without revoking cleanup" ||
    runtimeDockerTopology?.serialization !==
      "configuration, topology, and frozen workspace forbidden" ||
    runtimeDockerTopology?.status !==
      "implemented with checked launcher; workflow defined; live execution and record incorporation required"
  ) {
    fail("the runtime Docker topology contract is missing or inconsistent");
  }

  if (
    runtimeProducer?.assembly !== "internal/execution/runtimeevidence.New" ||
    runtimeProducer?.execution !== "(*runtimeevidence.EvidenceRun).Execute" ||
    runtimeProducer?.binding !==
      "checked profile and verifier, source commit and workflow-run inputs, producer-owned workflow and artifact identity, run-derived resources, canonical case order, capabilities, cleanup, and result" ||
    runtimeProducer?.caseRunner !==
      "internal/execution/runtimeevidence.NewLiveCases with runtimeevidence.NewConcreteScenario" ||
    runtimeLiveCaseBackend?.assembly !== "internal/execution/runtimeevidence.NewLiveCases" ||
    runtimeLiveCaseBackend?.binding !==
      "exact run-derived portable gateway, sandbox, provider, runtime, and workspace identities" ||
    runtimeLiveCaseBackend?.dispatch !==
      "twelve typed scenario methods in canonical profile order" ||
    runtimeLiveCaseBackend?.observationProof !==
      "fixed 32-byte SHA-256 supplied by the exact live scenario; raw observations are not retained" ||
    runtimeLiveCaseBackend?.observationCommitment !==
      "four-byte length-prefixed SHA-256 over the v1 domain, run, case, resources, UTC interval, and observation proof" ||
    runtimeLiveCaseBackend?.observationCommitmentDomain !==
      "dataground.openshell-runtime-live-observation/v1" ||
    runtimeLiveCaseBackend?.exposure !==
      "each receipt must attest completed inspection; native-protocol or upstream-endpoint exposure fails before commitment" ||
    runtimeLiveCaseBackend?.concurrency !==
      "one in-flight case; overlap, order drift, cancellation, backend failure, invalid receipts, and proof replay are terminal" ||
    runtimeLiveCaseBackend?.completion !==
      "atomic backend finalization after the twelfth case and before cleanup" ||
    runtimeLiveCaseBackend?.serialization !== "forbidden" ||
    runtimeLiveCaseBackend?.status !==
      "implemented with scenario driver, concrete probes, closed composition harness, and checked launcher; workflow defined; live execution and record required" ||
    runtimeScenarioDriver?.assembly !== "internal/execution/runtimeevidence.NewConcreteScenario" ||
    runtimeScenarioDriver?.binding !==
      "exact run-derived portable resources with separate provider lifecycle and Codex runtime probe ports" ||
    runtimeScenarioDriver?.dispatch !==
      "four provider lifecycle probes and eight runtime protocol probes in canonical evidence order" ||
    runtimeScenarioDriver?.assertions !==
      "one closed assertion shape per case; assertion substitution and extra claims fail closed" ||
    runtimeScenarioDriver?.exposure !==
      "each probe must attest inspection without native-protocol or upstream-endpoint exposure" ||
    runtimeScenarioDriver?.concurrency !==
      "single-use ordered state; overlap, cancellation, probe failure, binding drift, invalid assertions, and proof replay are terminal" ||
    runtimeScenarioDriver?.errors !==
      "native probe errors are replaced by stable scenario errors" ||
    runtimeScenarioDriver?.serialization !== "forbidden" ||
    runtimeScenarioDriver?.status !==
      "implemented with concrete probes, closed composition harness, and checked launcher; workflow defined; live execution and record required" ||
    runtimeOpenShellProviderProbes?.assembly !==
      "internal/execution/runtimeevidence.NewOpenShellProbes" ||
    runtimeOpenShellProviderProbes?.binding !==
      "run-derived durable isolation and operation identities, portable gateway, exact persisted execution, pinned loopback endpoint, Docker driver, and codex.app-server/v1 capability" ||
    JSON.stringify(runtimeOpenShellProviderProbes?.cases) !==
      JSON.stringify(["gateway-ready", "sandbox-ready", "artifact-export", "sandbox-teardown"]) ||
    runtimeOpenShellProviderProbes?.observationProof !==
      "domain-separated SHA-256 over the portable binding, UTC interval, private native routing identities, readiness state, and artifact digest" ||
    runtimeOpenShellProviderProbes?.artifact !==
      "exact run-derived sandbox path and content; exported bytes cleared after comparison" ||
    runtimeOpenShellProviderProbes?.failure !==
      "order drift, overlap, cancellation, native failure, binding mismatch, clock regression, artifact substitution, and uncertain teardown are terminal" ||
    runtimeOpenShellProviderProbes?.creation !==
      "pinned image, deny-all policy, run-derived provider profile, placement, and readiness are owned by the immutable execution creator" ||
    runtimeOpenShellProviderProbes?.serialization !== "configuration and adapter forbidden" ||
    runtimeOpenShellProviderProbes?.status !==
      "implemented with immutable execution creation, Codex runtime probes, closed composition harness, and checked launcher; workflow defined; live execution and record required" ||
    runtimeCodexRuntimeProbes?.assembly !== "internal/execution/runtimeevidence.NewCodexProbes" ||
    runtimeCodexRuntimeProbes?.binding !==
      "exact run-derived portable resources, exact persisted ready execution, fresh OpenShell runtime session per case, and pinned internal Codex client" ||
    JSON.stringify(runtimeCodexRuntimeProbes?.cases) !==
      JSON.stringify([
        "initialize",
        "turn-success",
        "turn-failure",
        "event-normalization",
        "interrupt",
        "cancellation",
        "command-approval",
        "file-change-approval",
      ]) ||
    runtimeCodexRuntimeProbes?.requests !==
      "fixed run-bound prompts with read-only sandboxing; approval cases alone enable interactive review and file-change stays within /sandbox" ||
    runtimeCodexRuntimeProbes?.observationProof !==
      "domain-separated SHA-256 over the portable binding, UTC interval, bounded normalized event transcript, and closed case outcome" ||
    runtimeCodexRuntimeProbes?.acceptance !==
      "exact success text, native terminal failure, process event lifecycle, interrupt cancellation, canceled wait, and denied typed approvals; start and transport failures are rejected" ||
    runtimeCodexRuntimeProbes?.limits !==
      "at most 256 normalized events and 4194304 canonical JSON bytes per case" ||
    runtimeCodexRuntimeProbes?.failure !==
      "order drift, overlap, caller cancellation, execution substitution, native failure, uncertain session close, invalid event sequence, endpoint or native-field exposure, clock regression, and outcome mismatch are terminal" ||
    runtimeCodexRuntimeProbes?.serialization !== "configuration and adapter forbidden" ||
    runtimeCodexRuntimeProbes?.status !==
      "implemented with immutable execution creation, closed composition harness, and checked launcher; workflow defined; live execution and record required" ||
    runtimeHarness?.assembly !== "internal/execution/runtimeevidence.NewHarness" ||
    runtimeHarness?.binding !==
      "one run, workflow provenance, exact persisted execution, shared store and provider ports, and exact sandbox, provider-binding, and workspace cleanup functions" ||
    runtimeHarness?.composition !==
      "constructs the OpenShell and Codex probe adapters, concrete scenario, live cases, and evidence run internally" ||
    runtimeHarness?.chronology !==
      "public construction owns time.Now and shares it across every evidence layer" ||
    runtimeHarness?.singleUse !== "shared irreversible evidence state across harness copies" ||
    runtimeHarness?.failure !==
      "invalid or typed-nil ports fail before execution; runtime failures are sanitized and incomplete results remain non-serializable" ||
    runtimeHarness?.serialization !== "configuration and harness forbidden" ||
    runtimeHarness?.status !==
      "implemented with immutable execution creation, runtime Docker topology, and checked launcher; workflow defined; live execution and record required" ||
    runtimeExecutionCreator?.assembly !==
      "internal/execution/runtimeevidence.NewExecutionCreator" ||
    runtimeExecutionCreator?.binding !==
      "one run-derived isolation domain, gateway, operation, sandbox, provider profile, and deterministic execution identity" ||
    runtimeExecutionCreator?.inputs !==
      "exact loopback Docker gateway, codex.app-server/v1 capability, digest-pinned sandbox image, and checked deny-all policy bytes and digest" ||
    runtimeExecutionCreator?.lifecycle !==
      "register and re-read the gateway, enable the exact provider profile, reserve placement, create once, and require a fresh exact ready observation" ||
    runtimeExecutionCreator?.recovery !==
      "observe deterministic persisted state before cancellation-independent termination; require a fresh exact terminal observation" ||
    runtimeExecutionCreator?.concurrency !==
      "shared irreversible create state across copies; overlap and replay poison creation without revoking cleanup authority" ||
    runtimeExecutionCreator?.serialization !== "configuration and creator forbidden" ||
    runtimeExecutionCreator?.status !==
      "implemented with runtime provider provisioning, Docker topology, and checked launcher; workflow defined; live execution and record incorporation required" ||
    runtimeCredentialSource?.assembly !==
      "internal/execution/runtimeevidence.NewRuntimeCredentialSource with NewRuntimeProviderFromCredentialSource" ||
    runtimeCredentialSource?.binding !==
      "one fresh absolute credential-bundle directory beneath an owner-controlled parent, containing only the four fixed Codex credential files" ||
    runtimeCredentialSource?.filesystem !==
      "non-symlink owner-held parent without group or world write, mode-0700 bundle, and single-link owner-held mode-0600 regular files of 1..65536 bytes held by exact filesystem identity" ||
    runtimeCredentialSource?.lifecycle !==
      "validate before acquisition, load once in fixed order, remove the exact files and empty bundle, synchronize the parent, then hand bytes directly to the runtime provisioner" ||
    runtimeCredentialSource?.failure !==
      "replay, overlap, cancellation, path substitution, extra entries, unsafe ownership or permissions, and uncertain removal fail closed without revoking exact cleanup authority" ||
    runtimeCredentialSource?.exposure !==
      "public callers receive only the runtime provisioner; credential bytes do not enter arguments, inherited environments, generic readers, serialization, or caller-visible return values" ||
    runtimeCredentialSource?.serialization !==
      "source configuration, provider-source configuration, source, credentials, and provisioner forbidden" ||
    runtimeCredentialSource?.status !==
      "implemented with Docker topology and checked launcher; workflow defined; live execution and record incorporation required" ||
    runtimeProvider?.assembly !== "internal/execution/runtimeevidence.NewRuntimeProvider" ||
    runtimeProvider?.binding !==
      "one run-derived Codex provider name under the exact runtime isolation domain and gateway, with immutable native ID and resource version retained only for cleanup" ||
    runtimeProvider?.credentials !==
      "exact access_token, refresh_token, account_id, and id_token fields; each 1..65536 bytes, passed only through an allowlisted empty child environment and cleared after the first attempt" ||
    runtimeProvider?.lifecycle !==
      "require fresh absence before one create attempt, then accept only fresh exact codex metadata with the four checked credential keys" ||
    runtimeProvider?.recovery !==
      "lost create acknowledgement accepted only after exact credential-safe observation; cleanup requires exact identity and fresh timestamped absence" ||
    runtimeProvider?.concurrency !==
      "shared irreversible provisioning state across copies; overlap and replay poison provisioning without revoking cleanup authority" ||
    runtimeProvider?.serialization !==
      "credentials, requests, configuration, and provisioner forbidden" ||
    runtimeProvider?.status !==
      "implemented with private credential acquisition, Docker topology, and checked launcher; workflow defined; live execution and record incorporation required" ||
    runtimeLauncher?.assembly !== "internal/execution/runtimeevidence.Launch" ||
    runtimeLauncher?.command !==
      "go run ./cmd/dataground-openshell-runtime-conformance --workspace-root <owner-only-mode-0700-directory> --credential-directory <fresh-private-bundle> --source-commit <commit> --workflow-run-id <id>" ||
    runtimeLauncher?.binding !==
      "one generated run ID, exact provenance, checked policy and topology, one in-memory store and provider, and direct provider-to-creator-to-harness composition" ||
    runtimeLauncher?.preflight !==
      "validate provenance and the pinned OpenShell version before Docker mutation or credential consumption" ||
    runtimeLauncher?.secretSource !==
      "accept only the private four-file credential bundle path; credential values never enter arguments or inherited environments" ||
    runtimeLauncher?.cleanup !==
      "retry exact sandbox, provider binding, credential bundle, private launcher workspace, and Docker topology cleanup under a bounded cancellation-independent context" ||
    runtimeLauncher?.output !==
      "result available only after harness cleanup and exact Docker topology teardown" ||
    runtimeLauncher?.serialization !== "configuration and live launcher workspace forbidden" ||
    runtimeLauncher?.status !==
      "implemented; workflow defined; live execution and record incorporation required" ||
    JSON.stringify(runtimeProducer?.cleanupOrder) !==
      JSON.stringify(["sandbox", "providerBinding", "workspace"]) ||
    runtimeProducer?.serialization !==
      "run forbidden; result only after every case and cleanup succeeds" ||
    runtimeProducer?.status !==
      "closed assembler, immutable execution creation, concrete probes, composition harness, runtime Docker topology, and checked launcher implemented; workflow defined; live execution and record required" ||
    runtimeProducerProfileBindings.some(
      (binding) => !runtimeEvidenceProfileSource.includes(JSON.stringify(binding)),
    ) ||
    !runtimeEvidenceSource.includes("func New(") ||
    !runtimeEvidenceSource.includes("func (run *EvidenceRun) Execute(") ||
    !runtimeEvidenceSource.includes("func (EvidenceRun) MarshalJSON(") ||
    !runtimeEvidenceSource.includes("func (result Result) MarshalJSON(") ||
    !runtimeEvidenceSource.includes("context.WithoutCancel(ctx)") ||
    !runtimeEvidenceSource.includes("ErrAlreadyStarted") ||
    !runtimeEvidenceSource.includes("ErrRunIncomplete") ||
    !runtimeEvidenceSource.includes("namesForRun(state.config.RunID)") ||
    !runtimeEvidenceSource.includes("Capabilities: capabilities()") ||
    !runtimeEvidenceSource.includes("previousFinishedAt := startedAt") ||
    !runtimeEvidenceSource.includes("FinalizeBinding(config.RunID, resources)") ||
    !runtimeLiveCaseSource.includes("func NewLiveCases(") ||
    !runtimeLiveCaseSource.includes("type LiveScenario interface") ||
    !runtimeLiveCaseSource.includes("func (cases *LiveCases) FinalizeBinding(") ||
    !runtimeLiveCaseSource.includes("liveObservationCommitmentDomain") ||
    !runtimeLiveCaseSource.includes("writeLiveCommitmentPart") ||
    !runtimeLiveCaseSource.includes("ExposureChecked") ||
    !runtimeLiveCaseSource.includes("!receipt.NativeProtocolExposed") ||
    !runtimeLiveCaseSource.includes("!receipt.UpstreamEndpointExposed") ||
    !runtimeLiveCaseSource.includes("ErrLiveCaseReplay") ||
    !runtimeScenarioSource.includes("func NewConcreteScenario(") ||
    !runtimeScenarioSource.includes("type ProviderProbes interface") ||
    !runtimeScenarioSource.includes("type RuntimeProbes interface") ||
    !runtimeScenarioSource.includes("func validProbeResult(") ||
    !runtimeScenarioSource.includes("ErrScenarioReplay") ||
    !runtimeScenarioSource.includes("func (ConcreteScenario) MarshalJSON(") ||
    !runtimeOpenShellProbeSource.includes("func NewOpenShellProbes(") ||
    !runtimeOpenShellProbeSource.includes('identity.Derived("iso", "runtime-conformance:"') ||
    !runtimeOpenShellProbeSource.includes('identity.Derived("op", "runtime-conformance:"') ||
    !runtimeOpenShellProbeSource.includes("state.store.GetGateway(") ||
    !runtimeOpenShellProbeSource.includes("state.provider.Observe(") ||
    !runtimeOpenShellProbeSource.includes("state.provider.Export(") ||
    !runtimeOpenShellProbeSource.includes("clear(result.Content)") ||
    !runtimeOpenShellProbeSource.includes("state.provider.Terminate(") ||
    !runtimeOpenShellProbeSource.includes("openShellProbeCommitmentDomain") ||
    !runtimeOpenShellProbeSource.includes("func (OpenShellProbeConfig) MarshalJSON(") ||
    !runtimeOpenShellProbeSource.includes("func (OpenShellProbes) MarshalJSON(") ||
    !runtimeCodexProbeSource.includes("func NewCodexProbes(") ||
    !runtimeCodexProbeSource.includes("state.provider.StartRuntime(") ||
    !runtimeCodexProbeSource.includes("codex.New(trackedSession)") ||
    !runtimeCodexProbeSource.includes("dgruntime.ApprovalLocked") ||
    !runtimeCodexProbeSource.includes("dgruntime.ApprovalInteractive") ||
    !runtimeCodexProbeSource.includes("dgruntime.SandboxReadOnly") ||
    !runtimeCodexProbeSource.includes("maxCodexProbeEvents") ||
    !runtimeCodexProbeSource.includes("maxCodexProbeEventBytes") ||
    !runtimeCodexProbeSource.includes("valueExposesNativeProtocol") ||
    !runtimeCodexProbeSource.includes("trackedCodexProbeSession") ||
    !runtimeCodexProbeSource.includes("codexProbeCommitmentDomain") ||
    !runtimeCodexProbeSource.includes("func (CodexProbeConfig) MarshalJSON(") ||
    !runtimeCodexProbeSource.includes("func (CodexProbes) MarshalJSON(") ||
    !runtimeExecutionCreatorSource.includes("func NewExecutionCreator(") ||
    !runtimeExecutionCreatorSource.includes("execution.VerifyEnforcementPolicy(") ||
    !runtimeExecutionCreatorSource.includes("state.provider.RegisterGateway(") ||
    !runtimeExecutionCreatorSource.includes("state.store.GetGateway(") ||
    !runtimeExecutionCreatorSource.includes("state.provider.EnableProviderProfiles(") ||
    !runtimeExecutionCreatorSource.includes("state.provider.SelectGateway(") ||
    !runtimeExecutionCreatorSource.includes("create := config.Provider.Create") ||
    !runtimeExecutionCreatorSource.includes("provider.CreateLocalDiagnostic") ||
    !runtimeExecutionCreatorSource.includes("state.create(") ||
    !runtimeExecutionCreatorSource.includes("state.waitForReady(") ||
    !runtimeExecutionCreatorSource.includes("context.WithoutCancel(ctx)") ||
    !runtimeExecutionCreatorSource.includes("state.cleanupPersisted(") ||
    !runtimeExecutionCreatorSource.includes("func (ExecutionCreationConfig) MarshalJSON(") ||
    !runtimeExecutionCreatorSource.includes("func (ExecutionCreator) MarshalJSON(") ||
    runtimeExecutionCreatorSource.includes("os/exec") ||
    runtimeExecutionCreatorSource.includes('"docker"') ||
    runtimeExecutionCreatorSource.includes('"openshell"') ||
    !runtimeCredentialSourceSource.includes("func NewRuntimeCredentialSource(") ||
    !runtimeCredentialSourceSource.includes("func NewRuntimeProviderFromCredentialSource(") ||
    !runtimeCredentialSourceSource.includes("func (source *RuntimeCredentialSource) load(") ||
    !runtimeCredentialSourceSource.includes("func (source *RuntimeCredentialSource) Cleanup(") ||
    !runtimeCredentialSourceSource.includes("exactRuntimeCredentialEntries") ||
    !runtimeCredentialSourceSource.includes("safeRuntimeCredentialParent") ||
    !runtimeCredentialSourceSource.includes("safeRuntimeCredentialDirectory") ||
    !runtimeCredentialSourceSource.includes("safeRuntimeCredentialFile") ||
    !runtimeCredentialSourceSource.includes("os.SameFile(") ||
    !runtimeCredentialSourceSource.includes("os.Remove(owned.path)") ||
    !runtimeCredentialSourceSource.includes("state.parent.Sync()") ||
    !runtimeCredentialSourceSource.includes("clearRuntimeProviderCredentials(&credentials)") ||
    !runtimeCredentialSourceSource.includes("func (CredentialSourceConfig) MarshalJSON(") ||
    !runtimeCredentialSourceSource.includes("func (RuntimeProviderSourceConfig) MarshalJSON(") ||
    !runtimeCredentialSourceSource.includes("func (RuntimeCredentialSource) MarshalJSON(") ||
    !runtimeCredentialSourceUnixSource.includes("stat.Uid == uint32(os.Geteuid())") ||
    !runtimeCredentialSourceUnixSource.includes("stat.Nlink == 1") ||
    runtimeCredentialSourceSource.includes("os.LookupEnv(") ||
    runtimeCredentialSourceSource.includes("os.Getenv(") ||
    runtimeCredentialSourceSource.includes("os.Environ(") ||
    runtimeCredentialSourceSource.includes("os/exec") ||
    runtimeCredentialSourceSource.includes('"docker"') ||
    runtimeCredentialSourceSource.includes('"openshell"') ||
    !runtimeProviderContractSource.includes("type RuntimeConformanceCredentials struct") ||
    !runtimeProviderContractSource.includes(
      "type RuntimeConformanceProviderProvisioner interface",
    ) ||
    !runtimeProviderContractSource.includes("func (RuntimeConformanceCredentials) MarshalJSON(") ||
    !runtimeProviderContractSource.includes(
      "func (RuntimeConformanceProviderRequest) MarshalJSON(",
    ) ||
    !runtimeProviderOpenShellSource.includes(
      "func (provider *Provider) CreateRuntimeConformanceProvider(",
    ) ||
    !runtimeProviderOpenShellSource.includes(
      "func (provider *Provider) ObserveRuntimeConformanceProvider(",
    ) ||
    !runtimeProviderOpenShellSource.includes("runtimeConformanceProviderKeys") ||
    !runtimeProviderOpenShellSource.includes("RunWithCredentials(") ||
    !runtimeProviderOpenShellSource.includes("clearRuntimeConformanceCredentialMap") ||
    runtimeProviderOpenShellSource.includes("os.Environ()") ||
    runtimeProviderOpenShellSource.includes('"sh", "-c"') ||
    !providerBindingCreateSource.includes("command.Env = make(") ||
    !runtimeProviderSource.includes("func NewRuntimeProvider(") ||
    !runtimeProviderSource.includes("func (provider *RuntimeProvider) Provision(") ||
    !runtimeProviderSource.includes("func (provider *RuntimeProvider) Cleanup(") ||
    !runtimeProviderSource.includes("ObserveRuntimeConformanceProvider(") ||
    !runtimeProviderSource.includes("CreateRuntimeConformanceProvider(") ||
    !runtimeProviderSource.includes("clearRuntimeProviderCredentials") ||
    !runtimeProviderSource.includes("context.WithoutCancel(ctx)") ||
    !runtimeProviderSource.includes("func (RuntimeProviderConfig) MarshalJSON(") ||
    !runtimeProviderSource.includes("func (RuntimeProvider) MarshalJSON(") ||
    runtimeProviderSource.includes("os/exec") ||
    runtimeProviderSource.includes('"docker"') ||
    runtimeProviderSource.includes('"openshell"') ||
    !runtimeHarnessSource.includes("func NewHarness(") ||
    !runtimeHarnessSource.includes("return newHarness(config, time.Now)") ||
    !runtimeHarnessSource.includes("NewOpenShellProbes(") ||
    !runtimeHarnessSource.includes("NewCodexProbes(") ||
    !runtimeHarnessSource.includes("NewConcreteScenario(") ||
    !runtimeHarnessSource.includes("NewLiveCases(") ||
    !runtimeHarnessSource.includes("newEvidenceRun(") ||
    !runtimeHarnessSource.includes("isNilHarnessPort") ||
    !runtimeHarnessSource.includes("func (HarnessConfig) MarshalJSON(") ||
    !runtimeHarnessSource.includes("func (Harness) MarshalJSON(") ||
    runtimeHarnessSource.includes("os/exec") ||
    runtimeHarnessSource.includes('"docker"') ||
    runtimeHarnessSource.includes('"openshell"') ||
    runtimeCodexProbeSource.includes("os/exec") ||
    runtimeOpenShellProbeSource.includes("os/exec") ||
    runtimeScenarioSource.includes("os/exec") ||
    runtimeScenarioSource.includes('"docker"') ||
    runtimeScenarioSource.includes('"openshell"') ||
    runtimeLiveCaseSource.includes("os/exec") ||
    runtimeLiveCaseSource.includes('"docker"') ||
    runtimeLiveCaseSource.includes('"openshell"') ||
    runtimeEvidenceSource.includes("os/exec") ||
    runtimeEvidenceSource.includes('"docker"') ||
    runtimeEvidenceSource.includes('"openshell"') ||
    packageJSON.scripts?.["openshell:runtime-evidence:run"] !==
      "go run ./cmd/dataground-openshell-runtime-conformance" ||
    !runtimeLauncherSource.includes("func Launch(") ||
    !runtimeLauncherSource.includes(
      `runtimeLauncherOpenShellVersion = "${profile.source.openshell.tag.slice(1)}"`,
    ) ||
    !runtimeLauncherSource.includes(
      'runtimeLauncherPolicyPath       = "deploy/openshell/policies/deny-all.yaml"',
    ) ||
    !runtimeLauncherSource.includes("runtimePolicySHA256") ||
    !runtimeLauncherSource.includes("ports.Check(ctx)") ||
    !runtimeLauncherSource.includes("topology.Start(ctx)") ||
    !runtimeLauncherSource.includes("ports.Register(ctx, runID)") ||
    !runtimeLauncherSource.includes("NewRuntimeProviderFromCredentialSource") ||
    !runtimeLauncherSource.includes("NewExecutionCreator") ||
    !runtimeLauncherSource.includes("NewHarness") ||
    !runtimeLauncherSource.includes("state.cleanup()") ||
    !runtimeLauncherSource.includes("context.WithTimeout(context.Background()") ||
    !runtimeLauncherSource.includes("func (LauncherConfig) MarshalJSON(") ||
    runtimeLauncherSource.includes("os.Environ()") ||
    runtimeLauncherSource.includes("os.LookupEnv(") ||
    !runtimeLauncherSource.includes('"HOME=" + home') ||
    !runtimeLauncherSource.includes('"XDG_CONFIG_HOME=" + home') ||
    !runtimeLauncherWorkspaceSource.includes("removeRuntimeLauncherDirectory(") ||
    runtimeLauncherWorkspaceSource.includes("RemoveAll(") ||
    !runtimeLauncherWorkspaceSource.includes("runtimeCredentialSingleLink(") ||
    !runtimeLauncherWorkspaceSource.includes("func (*runtimeLauncherWorkspace) MarshalJSON(") ||
    !runtimeLauncherCommandSource.includes("runtimeevidence.Launch(ctx, config)") ||
    !runtimeLauncherCommandSource.includes('"credential-directory"') ||
    !runtimeLauncherCommandSource.includes('"source-commit"') ||
    !runtimeLauncherCommandSource.includes('"workflow-run-id"') ||
    !runtimeDockerTopologySource.includes("func NewDockerTopology(") ||
    !runtimeDockerTopologySource.includes("readRuntimeTopologyFile(") ||
    !runtimeDockerTopologySource.includes("openRuntimeTopologyWorkspace(") ||
    !runtimeDockerTopologySource.includes("writeRuntimeTopologyJWT(") ||
    !runtimeDockerTopologySource.includes("runtimeCredentialOwnedByCurrentUser(") ||
    !runtimeDockerTopologySource.includes("runtimeCredentialSingleLink(") ||
    !runtimeDockerTopologySource.includes("command.Env = append(") ||
    !runtimeDockerTopologySource.includes('"compose"') ||
    !runtimeDockerTopologySource.includes('"--project-name"') ||
    !runtimeDockerTopologySource.includes('"inspect"') ||
    !runtimeDockerTopologySource.includes('"--volumes"') ||
    !runtimeDockerTopologySource.includes('"label=com.docker.compose.project="') ||
    !runtimeDockerTopologySource.includes("context.WithoutCancel(ctx)") ||
    !runtimeDockerTopologySource.includes("func (DockerTopologyConfig) MarshalJSON(") ||
    !runtimeDockerTopologySource.includes("func (DockerTopology) MarshalJSON(") ||
    runtimeDockerTopologySource.includes("os.Environ()") ||
    !runtimeEvidenceProfileSource.includes("func currentProfile() profile") ||
    Object.entries(expectedRuntimeReasonCodes).some(
      ([name, reason]) =>
        !runtimeEvidenceSource.includes(`Name: "${name}"`) ||
        !runtimeEvidenceSource.includes(`unsupported("${reason}")`),
    )
  ) {
    fail(
      "the runtime evidence producer, immutable execution creator, private credential source, runtime provider binding, Docker topology, concrete probes, closed composition harness, or checked launcher are missing, mutable, or overclaim live certification",
    );
  }

  await checkRuntimeWorkflowV2(root, fail);
}

async function checkRuntimeWorkflowV2(root, fail) {
  const runtimeEvidenceWorkflow = await readFile(
    resolve(root, ".github/workflows/openshell-runtime-conformance.yml"),
    "utf8",
  );
  const expectedRuntimeEvidenceWorkflowBindings = [
    "runs-on: ubuntu-24.04",
    "if: github.ref == 'refs/heads/main' && github.event_name == 'workflow_dispatch'",
    "environment: openshell-runtime-conformance",
    "permissions:\n  contents: read",
    "cancel-in-progress: false",
    "OPENSHELL_VERSION: v0.0.86",
    "OPENSHELL_PACKAGE: openshell_0.0.86-1_amd64.deb",
    "OPENSHELL_PACKAGE_SHA256: 3e757ca2f1e855d6e3bcc328fbd69e0441a9a6d01dfe14902f525185dd55ada4",
    "NVIDIA/OpenShell/releases/download/$OPENSHELL_VERSION",
    "sha256sum --check --strict -",
    'dpkg-deb --extract "$package" "$cli_root"',
    "CODEX_ACCESS_TOKEN",
    "CODEX_REFRESH_TOKEN",
    "CODEX_ACCOUNT_ID",
    "CODEX_ID_TOKEN",
    "umask 077",
    'install --directory --mode 0700 "$credential_directory"',
    'chmod 0600 "$credential_directory/access_token"',
    'chmod 0600 "$credential_directory/refresh_token"',
    'chmod 0600 "$credential_directory/account_id"',
    'chmod 0600 "$credential_directory/id_token"',
    "pnpm openshell:runtime-evidence:check",
    '--source-commit "$GITHUB_SHA"',
    '--workflow-run-id "$GITHUB_RUN_ID"',
    "dataground.dev/runtime-conformance-run",
    "runtime credential root remains",
    "profile.artifacts.supervisor",
    'for image in "$gateway_image" "$supervisor_image" "$sandbox_image"',
    "--filter label=com.docker.compose.project",
    "actions/upload-artifact@ea165f8d65b6e75b540449e92b4886f43607fa02",
    "if-no-files-found: error",
  ];
  const runtimeMaterializeStep = runtimeEvidenceWorkflow.indexOf(
    "- name: Materialize single-use runtime credentials",
  );
  const runtimeProduceStep = runtimeEvidenceWorkflow.indexOf(
    "- name: Produce and verify live runtime evidence",
  );
  const runtimeCleanupStep = runtimeEvidenceWorkflow.indexOf(
    "- name: Require complete resource removal",
  );
  const runtimeUploadStep = runtimeEvidenceWorkflow.indexOf(
    "- name: Upload verified runtime evidence",
  );
  const runtimeProduceSection =
    runtimeProduceStep < 0 || runtimeCleanupStep < 0
      ? ""
      : runtimeEvidenceWorkflow.slice(runtimeProduceStep, runtimeCleanupStep);
  if (
    expectedRuntimeEvidenceWorkflowBindings.some(
      (binding) => !runtimeEvidenceWorkflow.includes(binding),
    ) ||
    !runtimeEvidenceWorkflow.includes("on:\n  workflow_dispatch:\n\npermissions:") ||
    runtimeEvidenceWorkflow.includes("pull_request:") ||
    runtimeEvidenceWorkflow.includes("pull_request_target:") ||
    runtimeEvidenceWorkflow.includes("contents: write") ||
    runtimeEvidenceWorkflow.includes("secrets: inherit") ||
    runtimeEvidenceWorkflow.includes("install.sh") ||
    runtimeEvidenceWorkflow.includes("apt-get") ||
    runtimeEvidenceWorkflow.includes("systemctl") ||
    runtimeEvidenceWorkflow.includes("rm -rf") ||
    runtimeProduceSection.includes("secrets.") ||
    runtimeMaterializeStep < 0 ||
    runtimeProduceStep < 0 ||
    runtimeCleanupStep < 0 ||
    runtimeUploadStep < 0 ||
    runtimeMaterializeStep > runtimeProduceStep ||
    runtimeProduceStep > runtimeCleanupStep ||
    runtimeCleanupStep > runtimeUploadStep ||
    !runtimeEvidenceWorkflow
      .slice(runtimeCleanupStep, runtimeUploadStep)
      .includes("if: always()") ||
    !runtimeEvidenceWorkflow.slice(runtimeUploadStep).includes("if: success()")
  ) {
    fail("the live runtime evidence workflow is missing or unsafe");
  }
}
