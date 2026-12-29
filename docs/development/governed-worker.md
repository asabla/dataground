# Governed development worker

`dataground-worker` keeps the deterministic PostgreSQL reference driver as its default. An explicit `governed-development` mode composes the complete version 2 invocation lifecycle through the existing OpenShell admission, Codex runtime, durable interactive approval mediation, cancellation, Cedar authorization, decision-audit, provider-profile mediation, and artifact-finalization boundaries. Publication effects and version 1 invocation effects continue to use the deterministic reference driver.

This mode is intentionally limited to one development isolation domain, the pinned OpenShell `0.0.86` Docker profile at `http://127.0.0.1:8080`, provider profile `codex`, and anonymous path-style S3 on a loopback plaintext endpoint. The default `openshell-codex-development/v1` selection additionally requires runtime profile and gateway capability `codex.app-server/v1`, the development profile's exact digest-pinned sandbox image, and the checked deny-all enforcement-policy digest `sha256:a193c3421b98a1640aa099d91b528beaee91af2a14980ba423ac3050c40649a9`; profile drift fails before provider placement. The existing admission boundary then verifies the fetched policy bytes against that exact digest before sandbox creation. The mode does not add workload authentication, provider provisioning, production policy distribution, Rosetta materialization, audit export or retention, backend certification, or public execution guarantees. That default selection requires one operator-supplied, exact accepted runtime-certification manifest and its reviewed conformance pair. A separately selected experimental local acceptance profile is described below. No accepted runtime-conformance record or certification manifest is checked into the repository; the separately recorded local candidate diagnostics do not activate this mode, and this activation is not production certification.

The PostgreSQL schema must be current. The exact service revision must already have an immutable execution plan, enforcement-bundle catalog record and object, installed approval-capable version 3 or publication-capable version 5 invocation Cedar policy (version 6 for the source profile or version 7 for the owned workspace profile below), and a current `agent-inference` grant for every provider profile in that plan. The configured OpenShell gateway and `codex` provider must already exist. The [development provider command](development-provider.md) can install that provider on the retained operator-owned gateway; the separate grant remains required. The repository does not yet expose a supported public workflow for provisioning those execution inputs; missing or unavailable inputs fail closed through the durable retry or terminal-failure contracts.

To configure the invocation worker before the consumer publishes its reviewed draft, set `DATAGROUND_DEVELOPMENT_WAIT_FOR_PUBLICATION=true`. This option is valid only with `DATAGROUND_WORKER_MODE=governed-development`; the only accepted values are `true` and `false`. Omission or `false` retains the published-at-startup requirement. The process logs its scoped waiting state and polls only the configured isolation domain, service and revision. It rejects missing scope, a different runtime or capability set, retirement and unknown revision states. A draft remains an idle wait, including while its publication operation needs repair. A signal cancels the wait without starting execution resources.

Waiting starts no runtime verifier, OpenShell provider, interaction-expiry owner, outbox dispatcher or reconciler and does not claim readiness. Once the exact revision is published, normal composition verifies current runtime acceptance or certification, checks published scope again, and creates the same governed dependencies. Evidence expiry, withdrawal or changed deployment inputs while waiting cannot bypass these checks. Existing effect-time checks remain unchanged. Configure the separate [authorized publication consumer](governed-publication-queue.md#publish-through-the-authenticated-api) before submission as well; both processes can then start before the authenticated consumer requests publication. The publication worker exits with its terminal result, while the invocation worker enters its existing execution loop only after all startup checks pass.

The governed process also owns question and approval expiry for its configured isolation domain. Before startup completes it commits bounded question and approval expiry batches, then polls independently of the potentially blocking runtime reconciler every 250 ms. Each sweep shares a two-second database deadline across sequential batches of at most 100 due questions and 100 due approvals, using PostgreSQL time and row-lock skipping. Each batch locks at most 100 eligible invocation journals before selecting at most 100 interaction rows, so expiry follows the same lock order as runtime event writes and decisions. Busy journals remain eligible for the next sweep. Expiry atomically records the terminal state, invocation event, audit and outbox evidence under the respective actor `dataground-question-expiry` or `dataground-approval-expiry` and a fresh batch correlation; delivery already reserved becomes `delivery_unknown` and is never retried. Lost worker leases do not prevent expiry, and concurrent governed processes safely divide due rows through the database locks.

An expiry failure, a batch that exceeds its deadline, stale progress, or owner shutdown withholds governed readiness at the existing execution boundaries. A later successful batch restores that part of readiness without bypassing runtime certification. Expiry continues while certification readiness is lost, and shutdown cancels and joins the owner before closing other worker resources or the database pool. Reference mode starts no expiry owner. This supplies lifecycle maintenance for existing question and expiring approval records. The internal driver also has the question mediation described in [OpenShell development](openshell-local.md), but this command still builds question-disabled requests; question-mode activation and live question certification remain separate work. A running governed process is still required for this development maintenance path.

Question answers emit `interaction.question.answered`. Approval and question closure emit `interaction.approval.closed` or `interaction.question.closed`; expiry emits `interaction.approval.expired` or `interaction.question.expired`. A reserved delivery with an unconfirmed result emits `interaction.approval.delivery.unknown` or `interaction.question.delivery.unknown`. These are platform events in the existing `dataground.event/v1` envelope, with the exact invocation scope, transition actor and correlation. Payloads contain only `approvalId` or `questionId`, `state` and `version`; closure also carries `closedAt` and the bounded `closeReason`. Prompts, answers, native handles and effective approval decisions are excluded. An answered event records acceptance and does not assert native delivery. Event failure rolls back the state, audit and outbox changes; exact replay creates no additional event. The Workbench timeline presents these outcomes without offering another native send. Existing historical transitions are not backfilled; their authorized resource reads remain authoritative.

The governed outbox dispatcher claims only its configured isolation domain and rejects a foreign claim before publishing, acknowledgement or retry. The shared repository uses PostgreSQL time for eligibility and lease expiry, rechecks pending status after a concurrent row-lock wait, and derives retry exhaustion from the persisted attempt count. Reference workers retain the existing cross-domain development dispatch. The current development publisher acknowledges outbox rows locally; external delivery remains separate work. Interaction outcomes enter the invocation journal in their state-change transaction and do not depend on this publisher.

## Use a signed local candidate acceptance

Set `DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE=openshell-codex-candidate-development/v1` to select the [signed local acceptance](local-runtime-acceptance.md) boundary. Omitting this variable retains the stock certification requirement; an empty or unknown value fails. This is an explicit experimental service revision under ADR-022 and cannot satisfy production readiness.

Alongside the existing governed mode, isolation domain, gateway, workspaces and loopback S3 settings, supply these deployment-owned values:

```shell
DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE='openshell-codex-candidate-development/v1'
DATAGROUND_LOCAL_RUNTIME_SERVICE_ID='<accepted-service-id>'
DATAGROUND_LOCAL_RUNTIME_REVISION_ID='<accepted-revision-id>'
DATAGROUND_LOCAL_RUNTIME_ENVELOPE='/absolute/private/envelope.json'
DATAGROUND_LOCAL_RUNTIME_TRUST='/absolute/private/trust.json'
DATAGROUND_LOCAL_RUNTIME_EVIDENCE_DIRECTORY='/absolute/private/evidence'
DATAGROUND_LOCAL_RUNTIME_ENVELOPE_SHA256='<independently-accepted-envelope-sha256>'
DATAGROUND_LOCAL_RUNTIME_TRUST_SHA256='<independently-reviewed-trust-sha256>'
DATAGROUND_LOCAL_RUNTIME_SOURCE_REVISION='<exact-local-diagnostic-source-commit>'
DATAGROUND_LOCAL_RUNTIME_MINIMUM_GENERATION='1'
DATAGROUND_LOCAL_RUNTIME_IMAGE='ghcr.io/asabla/dataground-codex-candidate@sha256:<accepted-digest>'
DATAGROUND_LOCAL_RUNTIME_MODEL='<exact-accepted-model>'
DATAGROUND_LOCAL_RUNTIME_NODE_BINARY='/absolute/path/to/node'
DATAGROUND_LOCAL_RUNTIME_GITHUB_BINARY='/absolute/path/to/gh'
```

These are environment assignments for the worker process, using the pinned Node.js version and GitHub CLI 2.98.0. The GitHub binary's basename must be `gh`. Set `DATAGROUND_LOCAL_RUNTIME_REJECTED_IDS` to comma-separated acceptance IDs when rejecting prior records; omit it when the set is empty. This selection uses the local target and evidence settings instead of the stock `DATAGROUND_CERTIFIED_*` and `DATAGROUND_RUNTIME_CERTIFICATION_*` settings. It does not fall back to stock certification if local verification fails.

After any explicitly selected publication wait, startup verifies the independently pinned envelope and trust, local diagnostic and offline image signatures before rechecking the published revision or composing execution resources. Every existing readiness, effect, authorization, runtime renewal, artifact and completion check reruns that verifier. The subprocess inherits only an executable search path for the selected `gh` directory and system binaries; its signature-verification child uses the isolated offline environment. Output is bounded to 16 KiB, the operation has a 75-second deadline, upstream output is withheld on failure, and the worker checks the returned exact target, generation, rejection set, image, model, expiry and development limitations before allowing work.

The local execution plan must bind the accepted published image and the exact candidate policy digest `sha256:d7f510e5332068cea5106de5351973dc60f15e22e970fa9352a75d3bbd32b95d`; stock policy, alternate candidate image, provider substitution or profile drift fails before placement. Admission still hashes the actual fetched enforcement bytes before creating a sandbox. Runtime requests receive the accepted model from deployment configuration after validation; public invocation input cannot override it. Artifact paths and writable working directories remain constrained to `/sandbox`.

The worker snapshots its configuration at startup. Changing minimum generation, rejected IDs, trust or accepted envelope pins requires an operator-controlled restart; removing or altering an evidence file makes subsequent checks fail immediately. No durable acceptance-generation registry, live configuration refresh or upstream credential acquisition is introduced. This profile neither provisions the required published revision and policy/provider inputs nor establishes an end-to-end governed journey by itself. Local model credentials remain with OpenShell, and reference mode stays the default.

The governed worker selects the fixed OpenShell Codex provider in the native thread request. Its configuration names the literal `access_token` and `account_id` placeholders installed by the development provider command, uses the fixed ChatGPT Codex Responses endpoint, and disables native account discovery and WebSocket transport. OpenShell supplies the actual credentials through its existing mediated route; the adapter receives no credential values and reads no host account state. A native response that selects another provider, or omits that selection, fails before starting a turn. The generic Codex adapter remains separate for callers that do not use this provider boundary.

## Use strict local acceptance with a pinned deployment

On a Linux ARM64 host, select `openshell-codex-strict-candidate-development/v1` with a verified version 2 envelope, trust profile and evidence directory. This uses the common local acceptance settings above and the same exact service-revision scope, generation, rejection, model and expiry checks. The strict contract binds ARM64 publications for both Codex and the supervisor; the worker rejects other operating systems and architectures. It does not fall back to the version 1 local profile.

Supply these additional independent deployment pins:

```shell
DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE='openshell-codex-strict-candidate-development/v1'
DATAGROUND_LOCAL_RUNTIME_SUPERVISOR_IMAGE='ghcr.io/asabla/dataground-supervisor-candidate@sha256:<accepted-manifest-digest>'
DATAGROUND_LOCAL_RUNTIME_SUPERVISOR_LOCAL_IMAGE_ID='sha256:<accepted-local-image-identity>'
DATAGROUND_LOCAL_RUNTIME_GATEWAY_CONFIG_SHA256='<accepted-gateway-configuration-sha256>'
DATAGROUND_LOCAL_RUNTIME_TOPOLOGY_RUN_ID='<current-deployment-run-id>'
DATAGROUND_LOCAL_RUNTIME_GATEWAY_CONTAINER_ID='<exact-current-container-id>'
DATAGROUND_LOCAL_RUNTIME_GATEWAY_STARTED_AT='<exact-original-docker-start-timestamp>'
DATAGROUND_LOCAL_RUNTIME_TOPOLOGY_ROOT='/absolute/private/topology-root'
DATAGROUND_LOCAL_RUNTIME_DOCKER_BINARY='/absolute/path/to/docker'
```

All local profiles require each verifier field exactly once with its documented name, including the fields inside `scope`. The worker rejects ambiguous or unexpected fields before observing the gateway.

The supervisor publication, local image identity and configuration digest must match the verified v2 receipt. The execution plan must use the accepted Codex image and strict policy digest `sha256:a1d56c0470c3264c4c37183352d783ebb67911d92ef2eb6ec5f7c76c61f69f39`. A version 1 policy, different image, different model, missing strict field or certification claim fails before deployment observation or placement. The worker checks expiry again after observation, within the existing overall 75-second verification deadline.

The deployment identifiers refer to the current gateway, not the already-cleaned diagnostic run. Use the [operator-owned gateway command](development-gateway.md) to prepare the checked host-network topology and retain its owner-only workspace under `dg-runtime-topology-<current-deployment-run-id>`. The mounted configuration must have been staged more than one second before that process started. The observer requires a supported local Linux filesystem, a stable trusted host clock, access to the gateway process's `/proc` records and the local Docker socket. The ordinary bridged local Compose profile cannot satisfy this binding.

At startup and every existing readiness, governed effect, authorization, runtime renewal, artifact and completion boundary, the worker first verifies the signed acceptance and then rechecks the same deployment. Container replacement, restart, modified mounted configuration, invalid listeners, image substitution or unavailable observation prevents further work in that worker. A failed deployment observation remains rejected until an operator-controlled worker restart with reviewed pins. Worker shutdown and failed startup close observation handles without restarting, stopping or deleting the operator-owned gateway.

The worker does not provision this topology, publish images, create acceptance signatures or grant provider access. Preparing the required revision, policy, provider grants, accepted evidence and gateway remains an operator responsibility. This remains an experimental loopback development profile; reference mode is still the default and production release acceptance is not established.

## Use an accepted source plan

Select `DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE=openshell-codex-workspace-candidate-development/v1` only with the [version 3 local acceptance](local-runtime-acceptance.md#source-capable-runtime-acceptance), its independently pinned trust, and the strict gateway configuration above. Install the source catalog record, version 2 execution plan, and version 6 invocation policy, then [publish the exact draft](development-publication.md#publish-a-source-bound-draft). Activate the revision's [source-use grant](workspace-source-access.md) after publication. Keep the separate provider-profile grant current.

Add two operator-owned pins to the existing worker configuration:

```shell
DATAGROUND_WORKSPACE_PLAN_DIGEST='sha256:<reviewed-source-plan-digest>'
DATAGROUND_WORKSPACE_SOURCE_GRANT_GENERATION='1'
```

Both pins are required. The generation must be a canonical positive signed 64-bit integer; leading zeros are rejected. Source-free profiles reject either setting. Startup resolves the exact published revision and source plan, verifies its accepted image and strict policy, and requires its source storage profile to match the configured loopback S3 endpoint and bucket. The plan digest binds the complete source record. Source-backed admission requires that same plan and retains provider authorization before selection and creation. It grants no source read by itself.

The runtime driver uses the existing claim-bound preparation controller before reserving a native turn. It rechecks source Cedar authority and the exact source grant at read admission, read delivery, immediately before transfer, and completion. The certified provider repeats runtime acceptance and gateway observation before sending the archive. Transfer remains bounded by the earliest claim or source deadline. Lost acknowledgement requires exact read-back under a current claim; a replacement worker cannot reuse the previous fencing token's completion. Current runtime authorization and readiness are required again before the single-use runtime reservation and process startup.

The accepted model runs with interactive approvals and native workspace-write scope rooted at `/sandbox/workspace`. Declared artifacts must be inside that directory. Public input cannot select the source, source generation, model, working directory, or native permission mode. The helper installs a private copy inside the sandbox; it does not mount host source or expose repository credentials. The operator must exclude out-of-band native process startup in the managed sandbox so preparation remains inactive until the platform reserves the turn.

Cancellation preserves an existing execution whose exact revision selects a source. The source-only version 2 cancellation path cannot prove cleanup and retention, so it does not delete that sandbox or accept an earlier termination observation as safe completion. The operation remains `cancelling`, with an `unknown` outcome and the safe error code `WORKSPACE_RETENTION_REQUIRED`. Reconciliation after its existing deadline fails the operation and leaves the sandbox intact. A source invocation cancelled before admission can complete when no execution exists; a prepared admission with no execution receipt remains ambiguous. Source-free cancellation retains its existing behavior.

This check uses the immutable revision plan, so source-grant expiry, policy withdrawal and worker replacement cannot remove it. A completed change export alone does not permit deletion: the cancellation path still lacks authority to prove complete writer exclusion and declared-artifact retention. Cancellation removes the original runtime lease; it does not grant that worker permission to continue export past cancellation or its deadline. The operator must preserve the remaining sandbox. There is no automatic retention resolution or `termination_blocked` lifecycle in this profile.

This is an explicit development composition. Unit and PostgreSQL preparation tests cover its component boundaries, and separate candidate workflows test the helper through a real gateway. No model-backed v3 source acceptance or complete live source-worker run is incorporated in the repository. Repository provenance, writable-overlay accounting, change journals, checkpoints, export of changes before teardown, retention recovery, public source administration, and production certification remain required. Declared artifact export alone does not satisfy those requirements.

## Owned workspace export profile

The separate `openshell-codex-workspace-export-candidate-development/v1` worker profile consumes [version 4 local acceptance](local-runtime-acceptance.md#owned-runtime-and-change-export-acceptance). It requires all source-plan, source-grant, provider-grant and strict gateway pins above, plus an exact version 7 invocation policy. The signed receipt must include the source, native-owner and workspace-change helper contracts. Earlier acceptance and policy versions cannot enable it.

```shell
DATAGROUND_DEVELOPMENT_RUNTIME_PROFILE='openshell-codex-workspace-export-candidate-development/v1'
DATAGROUND_INVOCATION_ARTIFACT_MAX_BYTES='67108864'
```

The artifact limit must accommodate the bounded 64 MiB change artifact. This profile prepares the source through the existing grant checks, starts only the owned native transport, and rejects unowned startup. On a native outcome it retains declared artifacts and the native result, confirms durable cleanup, and retains the final workspace change artifact before completing the invocation effect. Every owned startup and change capture rechecks acceptance and the observed gateway; cleanup and retention also recheck current runtime and export authority. See [the completion and recovery boundary](workspace-change-export.md#verification-and-limits).

A replacement worker can finish a pending export from the original confirmed cleanup record without another agent turn. Missing cleanup proof or lost authority keeps the workspace retained. The owned cancellation path can retain changes using the original owner-stop receipt and a fresh cancellation claim, with independent current cancel, source-read and export permissions. It verifies retained bytes and accepted-image readiness before the invocation becomes cancelled. Missing proof or authority keeps `WORKSPACE_RETENTION_REQUIRED` visible. This path does not permit deletion. After deadline failure, an internal operator can explicitly request the bounded [cancellation retention recovery](workspace-change-export.md#recover-an-expired-owned-cancellation), or an authorized consumer can use the [public recovery command](workspace-change-export.md#public-retention-recovery) from the run. The worker cannot extend its own deadline. See [cancellation retention](workspace-change-export.md#verification-and-limits) for its audit and recovery boundaries. Operators must exclude all other writers. Publish its reviewed draft through the [v3 operator contract](development-publication.md#publish-an-owned-workspace-draft) or [version 6 authorized operation](governed-publication-queue.md#publish-an-owned-workspace-revision), then activate the source grant. The older source-publication contract cannot substitute for these inputs. Bounded local completion, cancellation, operator recovery and public recovery evidence is recorded in [governed source conformance](governed-source-conformance.md); operational worker acceptance remains separate.

`TestOwnedWorkspaceAcceptanceActualEvidence` checks the Go consumer against an ephemeral v4 test fixture produced by `scripts/local-runtime-acceptance-test-fixture.mjs`. Set `DATAGROUND_OWNED_RUNTIME_ACCEPTANCE_TEST_DIRECTORY` to that private fixture directory and use the pinned Node and GitHub CLI binaries on `PATH`. It verifies the real signature and image proofs, rejects a stale generation and source-only downgrade, and uses a test gateway observer. The check passed on 2026-10-30 with the retained v7 diagnostic and its exact published images. It creates no operational trust and does not start a worker.

### Rehearse a release change and rollback

The synthetic [worker migration tests](../../cmd/dataground-worker/runtime_migration_test.go) exercise readiness, owned startup and export with simulated verifier output and gateway observations. The standalone 0.1.14 receipt remains ineligible even if the image, model and helper contracts match. A failed gateway observation disables the checker for that worker's lifetime.

The [recovery rehearsal](../../cmd/dataground-worker/migration_recovery_test.go) uses the reconciler and claim routing with a simulated store and external effects. It loses the acknowledgement of a runtime or cancellation effect. Standalone and expired evidence cannot observe or repeat it. A replacement with valid evidence can confirm the original receipt without a second execution or cancellation.

To roll back after a failed deployment observation, close the failed worker, restore the compatible deployment and reviewed plan, then start a replacement with independently verified pins. Preserve the current generation floor and rejected acceptance IDs. If the previous acceptance is no longer valid, obtain a fresh one. Confirm readiness against the restored gateway before resuming work. These tests do not establish live deployment or rollback evidence.

## Install a reviewed execution plan

For the strict local profile, first [compile and install the checked development enforcement bundle](development-enforcement.md). Use that command's exact scoped bundle identifier and policy digest in the plan below. This supplies the policy object and immutable catalog binding; publication, approval policy, provider grants, and signed runtime acceptance remain separate prerequisites.

An operator with administrative database access can install the plan through `go run ./cmd/dataground-execution-plan-install`. This command exposes the existing immutable plan-binding transaction; it does not create a revision, publish enforcement material, grant provider access, or certify a runtime. The revision must already exist in the exact isolation domain with the plan's runtime profile and required capabilities. Complete provisioning of the other inputs above remains required.

Prepare one owner-only regular file containing the normalized `dataground.execution-plan/v1` contract from `internal/execution/plan.go`. Normalize the plan with `execution.NormalizeExecutionPlan`, serialize the returned plan with `json.Marshal`, and append exactly one newline: fields use the declared Go struct order, provider profiles and required capabilities are sorted and deduplicated, and no unknown fields, duplicate properties, additional JSON values, or extra whitespace are accepted. The maximum file size is 64 KiB. The reviewed digest is the lowercase `sha256:` value returned by `execution.DigestExecutionPlan`, which hashes the normalized compact JSON **without** the trailing newline. Review the environment, image, enforcement-bundle, runtime-matrix and provider-profile references against their deployment-owned evidence before installation; a matching digest establishes exact input identity, not certification of those references.

```shell
DATAGROUND_DATABASE_URL='<administrative-postgresql-url>' \
go run ./cmd/dataground-execution-plan-install \
  -plan-file '<owner-only-reviewed-plan.json>' \
  -plan-digest 'sha256:<reviewed-normalized-plan-digest>' \
  -isolation-domain '<exact-isolation-domain-id>' \
  -revision '<exact-service-revision-id>' \
  -actor '<authorized-operator-id>' \
  -correlation-id '<stable-installation-correlation-id>'
```

The command validates file identity, canonical content, explicit scope, attribution and digest before database access, then requires the current schema and uses a bounded database operation. Installation atomically writes the immutable plan and its `execution-plan.bind` audit record. Repeating the same normalized plan succeeds without changing the original attribution or duplicating audit evidence; changing any plan field for an already bound revision fails. If the commit acknowledgement is lost, retry the exact installation to resolve the outcome. The command emits no plan contents or database diagnostics.

The command also accepts the [version 2 source-selection contract](workspace-source-access.md#revision-source-selection), supported by migration 68. The source profile above accepts that version with its additional acceptance and source pins; other invocation worker profiles and the version 3 operator publication queue continue to reject it. The explicit version 5 authorized publication consumer can verify it. Removing the command does not remove installed plans; the existing append-only binding and governed effect-time authorization remain authoritative. A replacement plan requires a new service revision. Missing policy, enforcement material, provider grants or accepted runtime certification continues to block governed execution.

## Publish the strict development revision

After preparing the exact inputs, use the [governed development publication command](development-publication.md) to publish the draft revision. It reuses the signed acceptance and deployment verifier and commits the publication, audit, outbox event, and replay receipt atomically. Alternatively, the [authorized publication profile](governed-publication-queue.md#publish-through-the-authenticated-api) accepts a public request for one reviewed draft and completes it through the separate version 4 consumer. It requires a publication-capable version 5 policy. For source-backed revisions, select the version 2 API configuration and version 5 publication operation with the exact version 6 policy, as described in [source publication](governed-publication-queue.md#publish-a-source-backed-revision).

## API dispatch

The durable API can explicitly opt into this worker target without changing the public invocation route. Set `DATAGROUND_GOVERNED_DISPATCH_CONFIG_FILE` to an absolute path containing an owner-controlled regular file such as:

```json
{
  "contract": "dataground.api-governed-dispatch/v1",
  "isolationDomainId": "iso_00000000000000000001",
  "serviceId": "svc_00000000000000000001",
  "revisionId": "rev_00000000000000000001",
  "runtimeProfile": "codex.app-server/v1"
}
```

The configured API must use the same database as the worker. Invocation acceptance resolves the requested alias and verifies its published revision, service, isolation domain, and runtime profile against this complete immutable target in the command transaction. Any mismatch returns `INVOCATION_DISPATCH_TARGET_MISMATCH` without committing an invocation, execution operation, outbox event, command audit, or idempotency result. Omitting the file retains the existing reference behavior, and process-local API mode rejects the option.

This API constraint only determines which durable operation the governed worker may claim. Reference workers lease only `reference/v1` operations, while the governed worker leases only its exactly accepted service revision, so the two modes cannot race to execute this target. API action authorization still runs before command admission, and the governed worker remains authoritative for exact-revision Cedar authorization, provider-profile grants, runtime certification, OpenShell admission, claim fencing, cancellation, and artifact finalization. The configuration does not publish or provision the target revision, expose OpenShell details, enable non-loopback traffic, or establish production certification.

An approval identifier learned from `interaction.approval.requested` can be refreshed with `GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/approvals/{approvalId}`. The durable read matches the invocation path before disclosure and has its own audited API Cedar action, so reconnecting clients can observe the authoritative pending, resolved, delivering, or delivered version without depending on local event reconstruction. Pending approvals are resolved with `POST` to the same path. The JSON body contains `expectedVersion: 1` and a `decision` of `approve` or `deny`, and the request requires an `Idempotency-Key`. API Cedar authorizes the path-derived approval before the body is read. The exact revision-bound approval-capable invocation policy then evaluates the authenticated principal, normalized action, decision, and `entry` phase inside the durable idempotent command; its append-only decision record must commit before the result is released. The approval state, minimized resolution audit record, and sanitized `interaction.approval.resolved` event commit together. Migration 53 freezes the decision, deciding principal, correlation and resolution time through subsequent delivery transitions. An effective delivery decision can narrow an approval to denial, but cannot elevate a denial; the reserved effective decision is also immutable. Upgrade validates this bound against retained records, and downgrade cannot remove these protections while approvals remain. Exact command replay returns the original response without reevaluating a later policy generation. Delivery still performs the independent `effect` authorization immediately before reserving the native acknowledgement and may safely reduce an approved decision to deny. The waiting driver rechecks readiness before reading a resolution, after effect authorization, after reservation, and before committing delivery acknowledgement. The native write has a context deadline no later than the current claim lease or operation deadline; cancellation is checked before and after readiness verification. Readiness loss or an expired claim after reservation leaves delivery ambiguous and cannot trigger a second native write.

The public read and resolution responses contain only the platform approval identity, invocation identity, normalized requested action, state, version, decision, deciding principal, and timestamps. They do not expose the operation, effect, Codex request, provider profile, sandbox, or adapter-local approval identifier. These narrow development routes do not provide assignment, delegation, callbacks, modified requests, session-wide grants, or a production controller lease.

Select the mode with the complete environment below:

```sh
DATAGROUND_DATABASE_URL='postgres://dataground:dataground@127.0.0.1:5432/dataground?sslmode=disable' \
DATAGROUND_WORKER_MODE='governed-development' \
DATAGROUND_DEVELOPMENT_ISOLATION_DOMAIN_ID='iso_00000000000000000001' \
DATAGROUND_CERTIFIED_SERVICE_ID='svc_00000000000000000001' \
DATAGROUND_CERTIFIED_REVISION_ID='rev_00000000000000000001' \
DATAGROUND_RUNTIME_CERTIFICATION_MANIFEST='deploy/openshell/evidence/runtime-certification.json' \
DATAGROUND_RUNTIME_CONFORMANCE_EVIDENCE='deploy/openshell/evidence/openshell-runtime-conformance-v1.json' \
DATAGROUND_RUNTIME_CONFORMANCE_ACCEPTANCE='deploy/openshell/evidence/openshell-runtime-conformance-acceptance-v1.json' \
DATAGROUND_RUNTIME_CERTIFICATION_SHA256='<64 lower-case hex characters>' \
DATAGROUND_RUNTIME_CERTIFICATION_SOURCE_REVISION='<40 lower-case hex characters>' \
DATAGROUND_RUNTIME_CERTIFICATION_MINIMUM_GENERATION='1' \
DATAGROUND_OPENSHELL_GATEWAY_ID='gw_00000000000000000001' \
DATAGROUND_OPENSHELL_GATEWAY_ENDPOINT='http://127.0.0.1:8080' \
DATAGROUND_OPENSHELL_POLICY_WORKSPACE='/absolute/private/policy-workspace' \
DATAGROUND_OPENSHELL_EXPORT_WORKSPACE='/absolute/private/export-workspace' \
DATAGROUND_S3_ENDPOINT='http://127.0.0.1:8333' \
DATAGROUND_S3_BUCKET='dataground-development' \
DATAGROUND_S3_REQUEST_TIMEOUT='2m' \
DATAGROUND_INVOCATION_ARTIFACT_MAX_BYTES='16777216' \
go run ./cmd/dataground-worker
```

`DATAGROUND_OPENSHELL_BINARY` may select the installed CLI path; it defaults to `openshell`. The worker and development publication commands each select one runtime profile. That profile determines the OpenShell release, topology and workspace requirements. Both commands reject a mismatch when `DATAGROUND_OPENSHELL_EXPECTED_VERSION=0.0.86` is supplied as a release assertion. Local smoke receipts grant no governed runtime acceptance. Asserting 0.1.12 or 0.1.14 fails in both certified and experimental local acceptance modes. Both network endpoints must be plain HTTP loopback origins without embedded credentials, paths, queries, or fragments. The three certification inputs must be distinct clean repository-relative files. `DATAGROUND_RUNTIME_CERTIFICATION_REJECTED_IDS` may contain a comma-separated set of withdrawn or consumed certification identifiers; an empty value is rejected, so omit it when the set is empty. The worker disables proxy inheritance for S3. The S3 request timeout must be between one second and ten minutes. The policy and export workspaces must be distinct non-root absolute paths; their workspace implementations additionally require owner-held mode-0700 directories and exclusive locks. The artifact limit must be between one byte and one GiB.

Governed artifact declarations must use clean absolute file paths beneath `/sandbox`, such as `/sandbox/report.json`, matching the pinned OpenShell export boundary. The worker rejects other paths before opening the runtime and sets Codex's native writable working directory to `/sandbox` whenever artifacts are declared. Requests without artifacts retain read-only sandboxing. Shared runtime contracts remain provider-neutral; this restriction belongs to the explicit OpenShell worker composition.

Startup requires the exact database schema, validates the complete mode configuration, verifies the existing certification manifest checker against the exact target and active generation/replay inputs, proves that the published database revision belongs to that service, acquires both private workspaces, composes every governed dependency, verifies the pinned OpenShell CLI version, and idempotently registers the exact gateway configuration before polling begins. The worker leases operations only for the configured isolation domain, service, and revision; it cannot advance attempts or state for unrelated scope. It does not turn dependency availability into a false startup guarantee: gateway and object-store outages retain their existing durable reconciliation behavior.

Admission, runtime, approval resolution, and cancellation share the same exact-revision PostgreSQL policy source and audited Cedar authorizer. A completed allow, deny, or evaluator-unavailable outcome is withheld until its append-only invocation-decision row commits. The runtime route remains claim-bound, consumes one durable attempt before starting Codex, renews the exact lease, persists normalized events, validates the [completed answer](runtime-output.md) rather than streamed previews, exports declared artifacts through the private workspace, and verifies immutable object storage before catalog binding. Large completed answers use sensitive artifacts and bounded event previews; successful results return a versioned artifact reference after full-value validation. A completed answer that fails validation instead enters durable retention: the worker rechecks authorization and readiness, stores the exact text as a sensitive artifact, and records failure only after binding. A replacement worker can finish pending retention without native execution or workspace export. Interactive Codex prompts are assigned platform approval identifiers and atomically journaled with versioned pending state; resolution records the actual principal after entry authorization, and delivery reauthorizes immediately before reserving one native acknowledgement. Resolution takes the invocation journal lock before its approval lock, so concurrent decisions and runtime events allocate one ordered sequence. Entry authorization requires the original reserved attempt to match the current worker lease, and lease/deadline validity is checked again after authorization and in the consequential SQL writes. A failed or restarted delivery after reservation remains ambiguous and is never repeated. Any missing phase or typed-nil dependency prevents worker startup; no version 2 phase can silently fall back to the reference driver. The exact verifier is rerun before polling, every governed effect, native runtime start, periodic runtime lease renewal, artifact export, and durable runtime completion. Missing, substituted, expired, withdrawn, replayed, stale-generation, or mismatched evidence removes readiness and stops new claims. A change during a native turn interrupts the turn and leaves its single-use attempt ambiguous rather than repeating it. Restoring readiness always reruns the verifier; no accepted result is cached across a worker restart.

New approvals use `dataground.invocation-approval/v2` publicly and `dataground.invocation-runtime-approval/v2` internally. Migration 54 retains legacy v1 records without inventing expiry timestamps. New requests expire at the earlier of the durable operation deadline and 15 minutes after creation; an internal caller may request an earlier deadline. PostgreSQL checks expiry again when resolving, reserving delivery and recording acknowledgement. Pending or resolved requests become `expired`; a reserved delivery becomes `delivery_unknown`, preserving the original decision and preventing another send. Terminal transitions commit their safe invocation event, audit and outbox records together. A live worker can also close a request after cancellation or runtime failure; a lost worker lease cannot exercise that authority.

The public v2 representation includes `expiresAt` and, after closure, `closedAt` and `closeReason`. A new resolution of an expired or closed request returns HTTP 410 with `INVOCATION_APPROVAL_EXPIRED`; an existing command receipt retains its original idempotent response. The Workbench shows terminal expiry and uncertain delivery explicitly, stops offering decisions at the deadline, and checks the deadline again in the submission handler. The native delivery context is bounded by the approval, operation and current lease deadlines. Approval waiting shares the runtime event loop with normal event persistence, lease renewal and question mediation. The worker retains at most 256 independent adapter-local approval routes and polls one in round-robin order every 250 ms; a duplicate live handle or an exhausted bound fails closed. Native request clearance closes the corresponding durable record, and terminal draining closes queued requests without delivering them. Native interruption has a two-second acknowledgement deadline so an unresponsive runtime cannot hold terminal cleanup indefinitely. Approval discovery is available through the scoped collection described below.

## Provider credential mediation

The worker passes only the deployment-owned profile name to OpenShell. Provider keys, refresh tokens, cloud credentials, provider endpoints, and credential placement never enter the grant contract, execution plan, worker configuration, authorization decision, audit record, event, or harness request. OpenShell remains the credential holder and inference-routing boundary.

An authorized operator activates or revokes one exact sequential grant with the internal command. Activation times must be canonical UTC, already effective, no more than 24 hours apart, and still current when committed.

```sh
DATAGROUND_DATABASE_URL='<postgresql-url>' \
go run ./cmd/dataground-provider-credential-grant \
  -operation activate \
  -isolation-domain 'iso_00000000000000000001' \
  -revision 'rev_00000000000000000001' \
  -provider-profile 'codex' \
  -generation 1 \
  -activated-at '2026-08-09T10:00:00Z' \
  -expires-at '2026-08-09T18:00:00Z' \
  -actor 'operator-one' \
  -reason 'authorize reviewed OpenShell profile for this revision' \
  -correlation-id 'cor_00000000000000000001'
```

Use the next sequential generation with `-operation revoke` and omit both time flags for local revocation. Exact replay of the same generation is read-only; changed attribution or scope conflicts. Grant activation and revocation commit with the closed safe operator audit record. Every governed admission then records a separate append-only allow or deny for each requested profile at the admission boundary and again immediately before sandbox creation. Missing scope, a different domain or revision, an unregistered or substituted profile, expiry, and local revocation deny before the relevant provider effect.

The governed runtime checks the current `codex` grant for that revision before reserving or starting native work, immediately before starting the turn and at each active turn lease renewal. Each completed check records a separate `effect` decision with the invocation actor and correlation ID. A denial before reservation prevents startup. After reservation, a failed check leaves the attempt unconfirmed and preserves the replay fence. An active turn receives a bounded interrupt and its owner releases the adapter and session. Cancellation and retention still use their own authorization checks.

Revocation takes effect at the next check. The worker normally renews every ten seconds and bounds each grant lookup to one renewal interval. A blocked runtime or an in-flight provider request can outlast that interval. This is local enforcement, with no guarantee of immediate upstream termination.

Grant changes and authorization share the PostgreSQL sequence trigger's exact scope lock, including changes made through administrative SQL. Authorization waits for a pending change and checks the committed generation and PostgreSQL time after the lock is acquired. A cancelled wait records no completed authorization decision.

This boundary does not acquire, refresh, rotate, distribute, inspect, or revoke the actual provider credential. It does not prove provider-side revocation, OpenShell configuration, model routing, direct-provider reachability denial, or production readiness. Those remain deployment and certification gates.

## Recover approval discovery

`GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/approvals` lists retained approvals for one invocation under the separate `listInvocationApprovals` Cedar action on that invocation (ADR-007 and ADR-009). This grant discloses the public approval fields for that invocation; individual read and resolution grants remain separate. The route uses the existing authenticated principal, correlation and durable authorization audit boundary. It returns `Cache-Control: no-store` and never exposes native approval handles or execution routing.

The optional `limit` is 1–100, with a default of 50. Results use descending creation time and identifier, with an opaque `nextCursor` only when more rows exist. The cursor binds the domain, invocation and immutable ordering fields. Each page requires fresh authorization. Unknown parameters, repeated parameters, noncanonical limits, and malformed or substituted cursors fail closed. Missing invocations return 404; known invocations without durable approvals return an empty array. All retained states are included, including legacy v1 approvals, expiry and uncertain delivery.

Pages contain current state, not a frozen snapshot. New approvals and changes to earlier pages require a refresh from the first page. Listing grants no decision authority; callers must read the selected approval and use the existing versioned, idempotent resolution route. The Workbench invocation inspection now lists these requests independently of event replay. It validates each page against the active connection and invocation, clears displayed requests after a failed refresh or continuation, rejects repeated cursors and duplicate identifiers, and ignores late responses from a previous scope. Opening a request uses the existing authoritative read and decision flow; the collection provides no decision controls.

Migration 55 adds the bounded discovery index and authorization audit action. Stop old API and worker processes before migration because startup requires the exact schema version. Downgrade is possible only before any discovery authorization record exists; retained allow or deny evidence prohibits downgrade. Forward repair retains those records. No approval lifecycle or stored decision is changed by this migration.

## Recover question discovery

`GET /v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/questions` lists retained question summaries under the separate `listInvocationQuestions` Cedar action on the invocation (ADR-007 and ADR-009). Each summary contains the scoped identifiers, state, version, expiry, creation time and update time. It contains no prompts, options, answers, responder identity or native routing. Reading question content and submitting answers still require the existing separate grants.

This route uses the authenticated principal and durable authorization audit boundary, returns `Cache-Control: no-store`, and uses the same limit and cursor rules as approval discovery: default 50, maximum 100, descending creation time and identifier, scope-bound continuation, and fresh authorization on every page. All retained states are included. Pages show current state; refresh from the first page to discover new records or changes to earlier pages. A known invocation without durable questions returns an empty array. An absent invocation returns 404. Discovery provides no answer authority.

Migration 56 adds the question discovery index and authorization audit action. Stop old API and worker processes before migration because startup requires the exact schema version. Retained discovery authorization evidence prohibits downgrade; use forward repair after the first allow or deny record. This migration does not change question content or lifecycle state. The Workbench invocation inspection and service invocation history now list these summaries independently of event replay. The client rejects content-bearing or out-of-scope pages, repeated cursors, duplicate identifiers and late responses from another connection or invocation. Failed refreshes and continuations clear the displayed list. Opening a request uses the existing exact question read and answer workflow; the list itself has no answer controls.

A native interrupted turn records a failed runtime attempt with the safe internal code `RUNTIME_TURN_INTERRUPTED`. It cannot publish declared success artifacts or complete the invocation successfully. If the worker stops after recording that outcome, its replacement reads the same receipt and settles the invocation as failed without starting another native turn. An unavailable failure receipt leaves the outcome ambiguous. User-requested cancellation remains a separate, claim-fenced lifecycle command; the source-retention check above can prevent its completion. The runtime interruption event describes the native turn; the later platform failure event describes the invocation outcome.
