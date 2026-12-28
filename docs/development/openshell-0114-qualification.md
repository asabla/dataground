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
