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
