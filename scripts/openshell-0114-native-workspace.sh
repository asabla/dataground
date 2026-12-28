#!/usr/bin/env bash
# Run only on a disposable Linux amd64 Docker host with loopback ports 8080/8081 free.
set -euo pipefail
umask 077

image=${1:?expected a local Codex workspace candidate image ID}
[[ $# == 1 && "$image" =~ ^sha256:[0-9a-f]{64}$ ]]
revision=$(git rev-parse HEAD)
docker image inspect "$image" | jq -e --arg image "$image" --arg revision "$revision" '
  length == 1 and .[0].Id == $image and .[0].Architecture == "amd64" and
  .[0].Config.User == "sandbox" and (.[0].Config.Labels |
    .["dataground.dev.codex-compatibility-source"] == "4c70bff480af37b1bf1a9b352b8341060fe55755" and
    .["dataground.dev.workspace-source-contract"] == "dataground.workspace-source-materialization/v1" and
    .["dataground.dev.workspace-change-contract"] == "dataground.workspace-changes/v1" and
    .["dataground.dev.native-owner-contract"] == "dataground.native-owner/v1" and
    .["dataground.dev.workspace-source-revision"] == $revision and
    .["dataground.dev.workspace-export-revision"] == $revision and
    .["dataground.dev.certification-eligible"] == "false")' >/dev/null

archive=deploy/openshell/credential-evidence/0.1.14-inputs
topology=deploy/openshell/credential-evidence/0.1.14-qualification
release="$archive/local/release.json"
profile="$archive/local/providers/dataground-codex-chatgpt.yaml"
sha256sum --check --strict - <<PINS
f3549fde61787306c2f1fca441a2f45cb2b68d6db2f23984593c58a17aa0774c  $release
80e0ea5f51b6e33247f3e18f77c1645ab802a92c451ec016add35c794a1061c1  $profile
b48ef96bb2b099fdbd3a6bc9d8366be602acc4d4f0185df5162967de29261654  $topology/docker-compose.yml
d4b68c57a7e525fe90a03918377c41e486e8a9d99ae9ea8c2b3c0deed6bbb296  $topology/gateway.toml
PINS

run_id=$(openssl rand -hex 16)
project="dg_native_$run_id"
namespace="dg-canary-$run_id"
provider="dg-runtime-provider-$run_id"
root=$(mktemp -d)
compose=(docker compose --project-name "$project" --file "$root/docker-compose.yml")
cli=(env -i "HOME=$root/home" PATH=/usr/bin:/bin "$root/openshell" --gateway-endpoint http://127.0.0.1:8080 --workspace default)
started=false
bound=false
fixture="dg-native-fixture-$run_id"
base="$fixture-base"

check_residue() {
  local label containers volumes
  for label in "com.docker.compose.project=$project" "openshell.sandbox_namespace=$namespace"; do
    containers=$(docker ps --all --quiet --filter "label=$label") || return 1
    volumes=$(docker volume ls --quiet --filter "label=$label") || return 1
    [[ -z "$containers" && -z "$volumes" ]] || return 1
  done
}

cleanup() {
  local status=$?
  trap - EXIT
  if [[ "$bound" == true ]]; then
    "${cli[@]}" provider delete "$provider" >/dev/null || status=1
    "${cli[@]}" provider list --output json |
      jq -e '.providers == [] and .next_page_token == ""' >/dev/null || status=1
  fi
  if [[ "$started" == true ]]; then
    "${compose[@]}" down --volumes --remove-orphans || status=1
    check_residue || { echo "Native fixture cleanup unconfirmed" >&2; status=1; }
  fi
  docker image rm "$fixture" "$base" >/dev/null 2>&1 || true
  rm -rf -- "$root"
  exit "$status"
}
trap cleanup EXIT

mkdir "$root/home" "$root/state" "$root/build"
# The kernel test layer is strictly local and must never be published.
CGO_ENABLED=0 go test -c -o "$root/build/dataground-process-owner-test" ./internal/runtime/processowner
docker tag "$image" "$base"
docker build --network none --build-arg "RUNTIME_IMAGE=$base" --tag "$fixture" \
  --file deploy/openshell/workspace-source/OwnerFixture.Dockerfile "$root/build"
fixture_image=$(docker image inspect --format '{{.Id}}' "$fixture")
printf 'Source %s, candidate %s, test image %s\n' "$revision" "$image" "$fixture_image"

url=$(jq -er '.releaseBaseURL + "/v" + .version + "/" + .packages.amd64.name' "$release")
digest=$(jq -er .packages.amd64.sha256 "$release")
curl --fail --location --silent --show-error --retry 3 --max-redirs 5 \
  --proto '=https' --tlsv1.2 "$url" --output "$root/package"
printf '%s  %s\n' "$digest" "$root/package" | sha256sum --check --strict -
tar -xzf "$root/package" --no-same-owner -C "$root" openshell
printf '%s  %s\n' e8f0b6ad0b4fce6d484ef7b9e9e731d41c2618168ea4a24f9599eea6a32f9d73 "$root/openshell" | sha256sum --check --strict -
bash scripts/openshell-0114-qualification-tools.sh "$root/output"
mkdir "$root/tools"
mv "$root/output/usr/local/libexec" "$root/tools/"
# Scan the unmodified candidate before starting the separate native fixture.
DATAGROUND_TEST_0114_SCAN_IMAGE="$image" DATAGROUND_TEST_0114_TOOLS="$root/tools/libexec" \
  DATAGROUND_TEST_OPENSHELL_BINARY="$root/openshell" DATAGROUND_TEST_RUNTIME_TOPOLOGY_ROOT="$PWD" \
  go test ./internal/security/canarylauncher -run '^TestReleaseCandidateScan$' -count=1 -timeout=12m -v
# Exercise the diagnostic through workspace preparation using a synthetic
# bundle. The test substitutes a hard stop at the model harness boundary.
DATAGROUND_TEST_0114_SETUP_IMAGE="$image" DATAGROUND_TEST_0114_TOOLS="$root/tools/libexec" \
  DATAGROUND_TEST_OPENSHELL_BINARY="$root/openshell" DATAGROUND_TEST_RUNTIME_TOPOLOGY_ROOT="$PWD" \
  go test ./internal/execution/runtimeevidence -run '^TestReleaseDiagnosticSetup$' -count=1 -timeout=10m -v
cp "$topology/docker-compose.yml" "$root/"
sed "s/__RUN_ID__/$run_id/g" "$topology/gateway.toml" >"$root/gateway.toml"
node --input-type=module -e 'import { ensureLocalGatewayJWT } from "./scripts/openshell-local.mjs"; ensureLocalGatewayJWT(process.argv[1])' "$root"
docker_gid=$(stat -Lc '%g' /var/run/docker.sock)
group_id=$(id -g)
export DATAGROUND_CREDENTIAL_EVIDENCE_UID="$UID" DATAGROUND_CREDENTIAL_EVIDENCE_GID="$group_id"
export DATAGROUND_CREDENTIAL_EVIDENCE_DOCKER_GID="$docker_gid"
export DATAGROUND_CREDENTIAL_EVIDENCE_STATE_PATH="$root/state"
export DATAGROUND_CREDENTIAL_EVIDENCE_JWT_PATH="$root/gateway-jwt"
export DATAGROUND_CREDENTIAL_EVIDENCE_RUN_ID="$run_id"
export DATAGROUND_CREDENTIAL_EVIDENCE_GATEWAY="dg-canary-gateway-$run_id"
export DATAGROUND_CREDENTIAL_EVIDENCE_PROVIDER="$provider"

check_residue
node --input-type=module <<'JS'
import { createServer } from "node:net";
import { once } from "node:events";
for (const port of [8080, 8081]) {
  const listener = createServer().listen(port, "127.0.0.1");
  await once(listener, "listening");
  listener.close();
}
JS
started=true
"${compose[@]}" up --detach
curl --fail --silent --show-error --retry 30 --retry-connrefused --retry-delay 1 \
  --max-time 3 http://127.0.0.1:8081/readyz >/dev/null
"${cli[@]}" status --output json | jq -e '
  .status == "connected" and .server == "http://127.0.0.1:8080" and .version == "0.1.14"' >/dev/null
"${cli[@]}" provider profile import --file "$profile"
bound=true
env -i "HOME=$root/home" PATH=/usr/bin:/bin CHATGPT_ACCOUNT_ID=synthetic-account OPENAI_API_KEY=synthetic-token \
  "$root/openshell" --gateway-endpoint http://127.0.0.1:8080 --workspace default \
  provider create --name "$provider" --type dataground-codex-chatgpt \
  --credential CHATGPT_ACCOUNT_ID --credential OPENAI_API_KEY >/dev/null
"${cli[@]}" provider list --output json | jq -e --arg name "$provider" '
  .next_page_token == "" and (.providers | length) == 1 and
  .providers[0].name == $name and .providers[0].workspace == "default" and
  .providers[0].credential_keys == ["CHATGPT_ACCOUNT_ID", "OPENAI_API_KEY"]' >/dev/null

DATAGROUND_TEST_0114_RUN_ID="$run_id" DATAGROUND_TEST_0114_IMAGE="$fixture_image" \
  DATAGROUND_TEST_RUNTIME_TOPOLOGY_ROOT="$PWD" DATAGROUND_TEST_OPENSHELL_BINARY="$root/openshell" \
  go test ./internal/execution/runtimeevidence -run '^TestOpenShell0114NativeWorkspace$' \
    -count=1 -timeout=7m -v | tee "$root/test.log"
grep -q '^--- PASS: TestOpenShell0114NativeWorkspace ' "$root/test.log"
"${cli[@]}" sandbox list --output json |
  jq -e '.sandboxes == [] and .next_page_token == ""' >/dev/null
