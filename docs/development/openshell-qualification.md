# OpenShell 0.1.12 qualification

The [local release manifest](../../deploy/openshell/local/release.json) pins OpenShell 0.1.14 for ordinary loopback development. The archived [qualification candidate](../../deploy/openshell/credential-evidence/0.1.12-candidate.json) binds the release commit, four image roles, Codex version and six input files independently of the active local release. The [governed worker](governed-worker.md) uses its separately pinned 0.0.86 boundary and exact acceptance checks. Track qualification and the eventual cutover in [#487](https://github.com/asabla/dataground/issues/487).

| Gate | Recorded evidence | Required to advance 0.1.12 |
| --- | --- | --- |
| Ordinary release smoke | The [main-branch workflow](https://github.com/asabla/dataground/actions/runs/52205272752/attempts/1) records successful synthetic execution, cleanup and upload of a receipt for commit `c94b3321b4d301431f414cd6372e4f4880bd9e43`. | Review the attempt-specific receipt against the clean source revision with the [existing receipt procedure](openshell-local.md#openshell-0112-credential-evidence-candidate). Retain the exact receipt and verified run identity for later review. |
| Credential non-exposure | The incorporated [v3 evidence](../../deploy/openshell/evidence/openshell-credential-non-exposure-v3.json) applies to its exact 0.0.86 profile. The [retained 0.1.12 receipt](#receipt-for-independent-review) records the successful synthetic qualification run. | Independently verify the receipt, source revision, pinned inputs and cleanup evidence, then record approval in a separate acceptance pull request linked to #487. |
| Native runtime | The stock runtime evidence verifier and manifest contract exist. The [compatibility candidate](codex-compatibility.md) has independent native and offline checks for its exact image and supervisor combinations. | Record conformance for the exact proposed CLI, gateway, supervisor, sandbox image and provider binding. Require verified command/file behavior and denied effects, normalized runtime events, interruption, cancellation, failure, artifact behavior and cleanup. Use the reviewed [runtime evidence and scope-bound manifest contract](openshell-local.md#exact-runtime-certification-manifests) for the applicable profile. |
| Workspace operations | The [source and owned-export acceptance profiles](local-runtime-acceptance.md#owned-runtime-and-change-export-acceptance) bind exact image and helper contracts for the existing development profiles. | Prove source installation and exact replay, rejection across scopes, native owner teardown, binary change export, and cleanup before deletion against the proposed release's exact images and policy. Bind the evidence to the corresponding signed acceptance, source grant and execution plan before enabling the workspace profile. |

## Run and review synthetic qualification

The workflow uses a fresh loopback gateway, the archived provider profile and strict Rosetta policy, and the four digest-pinned images. It generates synthetic credentials for one run and checks seven surfaces covering sandbox processes, environment and filesystem, provider arguments, gateway and sandbox logs, and runtime errors. The version 2 receipt requires nonempty sandbox logs from the gateway's retained log window for the exact run-owned sandbox. The [first run](https://github.com/asabla/dataground/actions/runs/52281398870/attempts/1) recorded zero bytes from the workload's log directory, so it leaves the sandbox log gate open. Sandbox, provider, workspace and gateway cleanup must succeed before the command emits a report. CI independently checks for Docker and workspace residue before uploading the receipt.

A ready sandbox can precede its first retained log batch. Both 0.1.12 and 0.1.14 recheck the exact execution and sandbox every 500 ms after a successful empty read, within a 30-second deadline. The scanner receives the first nonempty batch from byte one. Command errors, cancellation and a persistently empty window fail qualification.

For a local run, use the checksum-verified OpenShell 0.1.12 CLI from the archived release manifest, a Linux Docker host with loopback ports 8080 and 8081 free, and a fresh owner-only directory outside the checkout.

```sh
pnpm openshell:credential-evidence:run --qualify-0.1.12 \
  --openshell-binary "$qualification_cli" \
  --workspace-root "$qualification_workspace" > "$qualification_report"
node scripts/check-openshell-0112-qualification.mjs --report "$qualification_report"
```

For acceptance review, select a successful main-branch workflow attempt. Check out the exact GitHub revision and download the receipt named `openshell-0112-synthetic-qualification-<run-id>-<attempt>`. Run `node scripts/check-openshell-0112-qualification.mjs --check <receipt.json>` and compare the file SHA-256 with that attempt's job summary. Compare the receipt's repository, workflow path, revision, run, attempt and event with GitHub's run metadata. Retain the verified receipt, run URL and digest before the artifact expires. The receipt contains content-free coverage and cleanup observations. Independent review, model-backed conformance and workspace acceptance remain separate gates.

## Receipt for independent review

The [retained version 2 receipt](../../deploy/openshell/evidence/openshell-0112-synthetic-qualification-52284621408-1.json) records nonempty scans of all seven surfaces using generated credentials, including 6,522 sandbox-log bytes. Every scan completed with zero matches. The receipt confirms removal of the sandbox, provider, verifier workspace and gateway. The workflow also checked Docker and workspace residue before uploading the artifact.

| Provenance | Value |
| --- | --- |
| Main source revision | `47e6cd396606bf0bc3aa417322ffa5f56bf29d29` |
| Workflow attempt | [52284621408, attempt 1](https://github.com/asabla/dataground/actions/runs/52284621408/attempts/1) |
| Uploaded artifact | [18045561740](https://github.com/asabla/dataground/actions/runs/52284621408/artifacts/18045561740) |
| Archive SHA-256 | `c40bb75d0ec204f84e123a2488cdaf109518e2649765c8a36ca0bf0c289dfa1f` |
| Receipt SHA-256 | `0f5809fd0a6e42f03b9978f890d42142632cea8d62d24890bc3d04ac3667d436` |

Repository tests verify the retained bytes, pinned qualification inputs and recorded workflow identity. The independent reviewer should compare these values with the [workflow job](https://github.com/asabla/dataground/actions/runs/52284621408/job/161692939119) and record approval in a separate acceptance pull request linked to #487. [PR #524](https://github.com/asabla/dataground/pull/524) preserved the receipt for review. Independent acceptance remains pending.

After acceptance, review a separate governed-worker cutover. It needs an end-to-end governed run from fresh provisioning through publication, invocation, cancellation, artifact or workspace export and cleanup, including restart or lost acknowledgement recovery. Exercise rollback to the prior accepted deployment and capture the outcome with exact source revisions and image digests. The release manifest and runtime eligibility stay separate throughout that review.
