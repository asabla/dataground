#!/usr/bin/env bash
set -euo pipefail
umask 077

output=${1:?expected a new absolute output directory}
[[ "$#" == 1 && "$output" == /* && "$output" != *,* ]]
mkdir -m 0700 -- "$output"
recipe=deploy/openshell/credential-evidence/0.1.14-inputs/local/Dockerfile
printf '%s  %s\n' 3bc4e70d6eda9c4e463c9232cf3724cc89ea461fe4023dcbcab8db614547cef7 "$recipe" |
  sha256sum --check --strict -

# Export only the two executables. The evidence gateway keeps its published
# registry digest and receives private, read-only copies from the launcher.
sed 's|^FROM quay.io/ai-openshell/gateway@.*|FROM scratch|' "$recipe" |
  docker buildx build --platform linux/amd64 --output "type=local,dest=$output" -
cd "$output/usr/local/libexec"
sha256sum openshell-driver-docker openshell-sandbox
sha256sum --check --strict - <<'PINS'
85e2cf8816ab508a3069326bab5f161d7686426e9908a05824485170d5304d86  openshell-driver-docker
a44a2b63388450e544ac3e9bb261fb4d4aec3250e6570d789a4fb5724dd10516  openshell-sandbox
PINS
