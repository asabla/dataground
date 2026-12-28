# OpenShell 0.1.14 synthetic qualification

The [ordinary smoke run](https://github.com/asabla/dataground/actions/runs/52305715746/attempts/1) exercised the local lifecycle. The [qualification workflow](../../.github/workflows/openshell-0114-qualification.yml) uses a separate run-owned gateway, fresh synthetic credentials and the archived strict Rosetta policy. It never needs a provider login or a billable model.

The [candidate](../../deploy/openshell/credential-evidence/0.1.14-candidate.json) binds the release commit, four image roles and seven archived files. The [qualification topology](../../deploy/openshell/credential-evidence/0.1.14-qualification) runs the published gateway by digest. The launcher verifies and copies the Linux amd64 CLI, Docker driver and sandbox executable into its private run directory. Only the driver and sandbox executable are mounted read-only into the gateway. The driver comes from the locked Desktop build and can report a development version ending in `g7cccb5afd`. Its binary SHA-256 is required independently of that version string.

## Run locally

Use an isolated Linux amd64 Docker host with BuildKit, Compose v2, Landlock ABI v3 or later and ports 8080 and 8081 free. Install the [checksum-verified 0.1.14 CLI](openshell-local.md) and repository dependencies. From a clean checkout, run the following commands in Bash.

```bash
set -euo pipefail
umask 077
root=$(mktemp -d)
mkdir -m 0700 "$root/work"
bash scripts/openshell-0114-qualification-tools.sh "$root/tools"
go run ./cmd/dataground-openshell-canary --qualify-0.1.14 \
  --qualification-tools "$root/tools/usr/local/libexec" \
  --openshell-binary "$(command -v openshell)" \
  --workspace-root "$root/work" > "$root/report.json"
node scripts/check-openshell-0114-qualification.mjs --report "$root/report.json"
```

The caller owns the temporary build output and report. On failure, inspect the reported stage and check for run-owned resources before retrying. A changed binary, missing input or unconfirmed cleanup blocks the report. Investigate any build mismatch before reviewing a replacement pin.

## Review a receipt

Select a successful push to `main` and check out the exact workflow revision. Verify the build, live run, independent residue check and upload steps all succeeded on the same attempt. Download `openshell-0114-synthetic-qualification-<run-id>-<attempt>` and compare the archive SHA-256 with GitHub's artifact metadata. Compare the receipt SHA-256 with the job summary, then run `node scripts/check-openshell-0114-qualification.mjs --check receipt.json`. Compare the recorded repository, workflow path, revision, run, attempt and event with GitHub independently.

All seven scans must inspect bytes and find zero matches. They cover sandbox processes, environment and filesystem, provider arguments, gateway logs, the retained sandbox log window and runtime errors. Cleanup covers the sandbox, provider, verifier workspace and gateway. The workflow checks residual containers, volumes and workspace entries before publication.

A successful receipt covers synthetic non-exposure on those inputs only. Independent review, native runtime conformance, workspace acceptance and a separately reviewed cutover with rollback evidence remain outstanding. The [0.1.12 receipt](openshell-qualification.md) retains its own review history. The [governed worker](governed-worker.md) remains pinned to 0.0.86.

## Receipt for independent review

The [retained 0.1.14 receipt](../../deploy/openshell/evidence/openshell-0114-synthetic-qualification-52313906580-1.json) records seven nonempty scans with zero synthetic credential matches. The launcher confirmed removal of the sandbox, provider binding, workspace and gateway. The [qualification job](https://github.com/asabla/dataground/actions/runs/52313906580/job/161791119850) checked for residual containers, volumes and workspace entries before uploading the receipt.

| Provenance | Value |
| --- | --- |
| Main source revision | `d63fdd3a82e88bff711f4543bff20e34234bface` |
| Workflow attempt | [52313906580, attempt 1](https://github.com/asabla/dataground/actions/runs/52313906580/attempts/1) |
| Uploaded artifact | [18059156146](https://github.com/asabla/dataground/actions/runs/52313906580/artifacts/18059156146) |
| Archive SHA-256 | `296e3da56892e20fb93c2425e13356beffbeb7df8a5cf61e27a7c118bc06c260` |
| Receipt SHA-256 | `02911f10438f0776252c1ba212f7592b8f2a16de39c5671f07cc6a5249dc1d93` |

| Surface | Bytes inspected |
| --- | ---: |
| sandbox-process | 983 |
| sandbox-environment | 706 |
| sandbox-filesystem | 400 |
| provider-arguments | 78 |
| gateway-logs | 30,417 |
| sandbox-logs | 4,099 |
| runtime-errors | 252 |

Repository tests check the retained bytes, pinned inputs and workflow identity. Independent acceptance remains pending. Record any approval in a separate review against this exact revision and attempt.

## Synthetic native and workspace compatibility

The [Codex compatibility workflow](../../.github/workflows/codex-compatibility.yml) runs a separate Linux amd64 test on relevant pull requests and pushes to main. It builds the [experimental Codex candidate](codex-compatibility.md) with the source, export and native owner helpers from the tested revision. The test adds a disposable process-owner test binary to a separate image. The publication job never selects that layer.

The [fixture](../../scripts/openshell-0114-native-workspace.sh) checks the source revision and local image ID, verifies the archived 0.1.14 inputs and starts the stock gateway and supervisor with private state. It imports the archived provider profile into the isolated gateway and binds generated test resources to synthetic credentials. Only the local diagnostic operation accepts the local image ID. It requires the strict Rosetta policy, one registered provider and matching CLI and gateway versions.

The test installs synthetic source twice, refuses a different archive and a foreign scope, and reads binary data, a contained link and an executable through Codex. It checks read-only and workspace writes, denied effects, artifact download, exact binary export and replay, and rejection of an escaping link. A detached writer must stop before the last two exports can agree. The workflow checks sandbox and provider removal and rejects leftover containers or volumes.

To repeat the test on a disposable Linux amd64 Docker host, use the workflow's build step from the same checkout. With the resulting local image ID, free loopback ports 8080 and 8081 and the repository toolchain, run `bash scripts/openshell-0114-native-workspace.sh "$candidate_image"`. A skipped Go test fails the fixture.

This test submits no model turns. It exercises the experimental Codex image with the stock 0.1.14 supervisor. The [signed runtime and workspace acceptance profiles](local-runtime-acceptance.md) still require independent image verification, model-backed diagnostics and reviewer approval. The credential receipt above covers its original workload only.

## Evidence for independent review at 69137f9a

**Pending independent review.** All three jobs below ran on the same [main revision](https://github.com/asabla/dataground/commit/69137f9a3cd88d676c91f5cd1a095fe9467d087b) after the native test landed. The earlier credential receipt above belongs to a different revision. Use the records below together when reviewing this revision.

| Evidence | Attempt 1 | Result |
| --- | --- | --- |
| [Local smoke](../../deploy/openshell/evidence/0.1.14-69137f9a/smoke.json) | [52326171935](https://github.com/asabla/dataground/actions/runs/52326171935/job/161833149291) | Local lifecycle, strict policy, synthetic environment check, app-server initialization and cleanup passed. |
| [Credential qualification](../../deploy/openshell/evidence/0.1.14-69137f9a/receipt.json) | [52326171934](https://github.com/asabla/dataground/actions/runs/52326171934/job/161833149369) | Seven nonempty scans covered 37,494 bytes with zero matches. The launcher removed all four resources and the workflow found no residue. |
| Native compatibility | [52326171974](https://github.com/asabla/dataground/actions/runs/52326171974/job/161833150181) | The 0.1.14 step confirmed restricted commands, workspace replay and scope checks, native owner shutdown and identical repeated binary exports. Publication was skipped. |

The credential scan used the stock workload. The Linux amd64 native job built the experimental Codex candidate `sha256:cf6bc507cb5801cf9baeb65cbaa476f6e48d56863082bbfa676f01c70b09a37b` and ran the 0.1.14 checks on its disposable test layer `sha256:03e68f40f74de99c5c731982967d567108c5a05b7fe0bbc51be16e3fde80be48`. Neither local image ID is a signed publication digest. Credential coverage for the stock workload does not transfer to the test layer.

### Reproduce the review

1. Run `node scripts/openshell-0114-review.mjs` with repository dependencies and GitHub CLI access to Actions. It verifies the retained receipt digests and qualification contract, then reads the three pinned attempts and checks their repository, main revision, job identities and required steps. The offline receipt checks also run in `node --test scripts/openshell-0114-review.test.mjs`. Online checks fail if GitHub no longer serves an attempt.
2. Independently compare the archive digests with GitHub artifact metadata and the receipt digests with the job summaries. While available, download the archives and compare the extracted files byte for byte with the retained receipts. The command above does not download the archives or interpret job logs.
3. Inspect the native job's 0.1.14 step for the source and image IDs above, the passing `TestOpenShell0114NativeWorkspace` and gateway removal. Record the reviewer's decision, scope, revision and attempts in a separate review. Keep any missing evidence explicit.

| Original artifact | Archive SHA-256 | Receipt SHA-256 |
| --- | --- | --- |
| [Smoke](https://github.com/asabla/dataground/actions/runs/52326171935/artifacts/18062693726) | `ffae773478adbbf3d38b40d798bf5cda5ba1040fa283f73e4d100b87efe1a332` | `cdccb507bcbe324c616152b21b0e490e310a263df2a60523abc564b316c98b51` |
| [Qualification](https://github.com/asabla/dataground/actions/runs/52326171934/artifacts/18061154736) | `f12b64dc5dc14d9eb63ac7255cda2e079d5ef0a206ad4cd096792417c70a5749` | `46321513ca95a387071193104c5c804e453f471209d9169def0f4350f43f2d84` |

### Signing decision

**No 0.1.14 runtime acceptance can be issued from these inputs.** The [owned workspace v4 verifier](local-runtime-acceptance.md#owned-runtime-and-change-export-acceptance) binds the [checked 0.0.86 profile](../../deploy/openshell/development-profile.json), independently verified ARM64 publications and a fresh model-backed v7 diagnostic. It also requires operator-pinned trust and an authorized reviewer's signature for one service revision. The synthetic receipts cannot replace the diagnostic, and the historical ARM64 diagnostics are outside the 24-hour window.

The [standalone v5 verifier](local-runtime-acceptance.md#openshell-0114-standalone-acceptance) now defines the Linux amd64 evidence required for 0.1.14. A reviewer still needs a signed Codex publication, a seven-surface synthetic scan of that exact image, the pinned stock supervisor and a fresh model-backed v9 diagnostic. The native job above used a disposable test layer and cannot supply those proofs. Keep the existing worker pin until independent acceptance, governed lifecycle verification and rollback review are complete.

## Published Linux amd64 candidate

This candidate checks Landlock and per-task child visibility before native
startup. The [previous publication](https://github.com/asabla/dataground/blob/d67a3411c3129a5a54a1223cf19cc26e51970525/docs/development/openshell-0114-qualification.md#published-linux-amd64-candidate)
predates that check. Keep its evidence separate.

[Publication 52390421696, attempt 1](https://github.com/asabla/dataground/actions/runs/52390421696/attempts/1)
built the workspace-export image at `d67a3411c3129a5a54a1223cf19cc26e51970525`.
The [native job](https://github.com/asabla/dataground/actions/runs/52390421696/job/162053269308)
tested the candidate and a separate process-owner fixture. The
[publication job](https://github.com/asabla/dataground/actions/runs/52390421696/job/162060771672)
published and attested the candidate.

| Identity | Digest |
| --- | --- |
| `ghcr.io/asabla/dataground-codex-candidate` manifest | `sha256:d9163c8b70a497e1a15f42794c9dc549b347024111b4343ae2e81dbda69644d4` |
| Manifest configuration and tested image ID | `sha256:607684b3ffcabdfb342404f481d72239a24f5a6394c8476551043ae7afaa874a` |
| Unpublished test fixture to exclude | `sha256:7988afa8736f9f08573a73c0b2a6f8704d4e659309812aa494231c7313c52468` |

The [published candidate scan](../../.github/workflows/openshell-0114-publication.yml)
verifies the GitHub signature, completed workflow attempt, helper revisions
and stock supervisor before running seven synthetic checks on the pulled
image. Review the job summary only after the cleanup step passes. For
[standalone v5 acceptance](local-runtime-acceptance.md#collect-a-v9-diagnostic),
an operator must still review the trust pins, collect a fresh scan together
with the local model diagnostic and obtain independent approval.
