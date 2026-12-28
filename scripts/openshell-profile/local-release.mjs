import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

export async function checkLocalRelease(root, packageJSON, fail) {
  const localRelease = JSON.parse(
    await readFile(resolve(root, "deploy/openshell/local/release.json"), "utf8"),
  );
  const localCompose = await readFile(
    resolve(root, "deploy/openshell/local/docker-compose.yml"),
    "utf8",
  );
  const driverBuild = await readFile(resolve(root, "deploy/openshell/local/Dockerfile"), "utf8");
  const driver = localRelease.dockerDriver;
  const localGatewayConfig = await readFile(
    resolve(root, "deploy/openshell/local/gateway.toml"),
    "utf8",
  );
  const localCodexProfile = await readFile(
    resolve(root, "deploy/openshell/local/providers/dataground-codex-chatgpt.yaml"),
    "utf8",
  );
  const localCodexSmoke = await readFile(
    resolve(root, "scripts/openshell-codex-smoke.mjs"),
    "utf8",
  );
  if (
    !/^0\.\d+\.\d+$/u.test(localRelease.version) ||
    !/^[a-f0-9]{40}$/u.test(localRelease.sourceCommit) ||
    localRelease.releaseBaseURL !== "https://github.com/ai-openshell/openshell/releases/download" ||
    Object.entries({ amd64: "x86_64", arm64: "aarch64" }).some(
      ([arch, target]) =>
        localRelease.packages?.[arch]?.name !== `openshell-${target}-unknown-linux-musl.tar.gz` ||
        !/^[a-f0-9]{64}$/u.test(localRelease.packages[arch].sha256),
    ) ||
    !/^quay\.io\/ai-openshell\/gateway@sha256:[a-f0-9]{64}$/u.test(localRelease.images?.gateway) ||
    !/^quay\.io\/ai-openshell\/sandbox@sha256:[a-f0-9]{64}$/u.test(
      localRelease.images?.sandboxRuntime,
    ) ||
    !/^quay\.io\/ai-openshell\/supervisor@sha256:[a-f0-9]{64}$/u.test(
      localRelease.images?.supervisor,
    ) ||
    !/^ghcr\.io\/nvidia\/openshell-community\/sandboxes\/base@sha256:[a-f0-9]{64}$/u.test(
      localRelease.images?.workload,
    )
  ) {
    fail("the ordinary local OpenShell release pins are missing or invalid");
  }
  const localReleaseSuffix = `v${localRelease.version.replaceAll(".", "-")}`;
  const localStatePath = `/var/lib/openshell-dataground-${localReleaseSuffix}`;
  const localGatewayID = `dataground-local-${localReleaseSuffix}`;
  if (
    !/^[a-f0-9]{40}$/u.test(driver?.desktopCommit) ||
    !/^[a-f0-9]{64}$/u.test(driver?.archiveSHA256) ||
    !/^rust:1\.99\.1-trixie@sha256:[a-f0-9]{64}$/u.test(driver?.builder) ||
    !driverBuild.includes(`FROM ${driver.builder} AS driver\n`) ||
    !driverBuild.includes(
      `ADD --checksum=sha256:${driver.archiveSHA256} https://codeload.github.com/ai-openshell/desktop/tar.gz/${driver.desktopCommit} /tmp/desktop.tar.gz\n`,
    ) ||
    !driverBuild.includes(
      `git+https://github.com/ai-openshell/openshell#${localRelease.sourceCommit}"`,
    ) ||
    !driverBuild.includes("cargo build --locked --release --bin openshell-driver-docker") ||
    !driverBuild.includes(`FROM ${localRelease.images.sandboxRuntime} AS runtime\n`) ||
    !driverBuild.endsWith(
      `FROM ${localRelease.images.gateway}\nCOPY --from=driver /src/target/release/openshell-driver-docker /usr/local/libexec/openshell-driver-docker\nCOPY --from=runtime /openshell-sandbox /usr/local/libexec/openshell-sandbox\n`,
    )
  ) {
    fail("the local Docker driver build must match the pinned gateway and Desktop sources");
  }
  if (
    !localCompose.includes("    build: .\n") ||
    localCompose.includes("image:") ||
    !localCompose.includes('command: ["--config", "/etc/openshell/gateway.toml"]') ||
    !localCompose.includes('user: "0"') ||
    !localCompose.includes('- "127.0.0.1:8080:8080"') ||
    !localCompose.includes('- "127.0.0.1:8081:8081"') ||
    !localCompose.includes("- /var/run/docker.sock:/var/run/docker.sock") ||
    !localCompose.includes(`source: ${localStatePath}\n`) ||
    !localCompose.includes(`target: ${localStatePath}\n`) ||
    !localCompose.includes("create_host_path: true") ||
    !localCompose.includes(`source: "\${DATAGROUND_OPENSHELL_LOCAL_JWT_PATH:?required}"`) ||
    !localCompose.includes("target: /run/dataground-local/gateway-jwt") ||
    !localCompose.includes(`OPENSHELL_DB_URL: "sqlite:${localStatePath}/gateway.db?mode=rwc"`) ||
    localCompose.includes("DATAGROUND_CREDENTIAL_EVIDENCE") ||
    localCompose.includes("DATAGROUND_RUNTIME_CONFORMANCE") ||
    localCompose.includes("network_mode: host") ||
    localCompose.includes(":latest") ||
    localCompose.includes("0.0.0.0")
  ) {
    fail("the ordinary local Compose topology is missing or unsafe");
  }
  if (
    !localGatewayConfig.includes(`supervisor_image = "${localRelease.images.supervisor}"`) ||
    !localGatewayConfig.includes('sandbox_runtime_path = "/usr/local/libexec/openshell-sandbox"') ||
    localGatewayConfig.includes("sandbox_runtime_image") ||
    !localGatewayConfig.includes(`default_image = "${localRelease.images.workload}"`) ||
    !localGatewayConfig.includes("version = 2") ||
    !localGatewayConfig.includes('compute_driver = "docker"') ||
    !localGatewayConfig.includes('image_pull_policy = "if_not_present"') ||
    !localGatewayConfig.includes('bind_address = "0.0.0.0:8080"') ||
    !localGatewayConfig.includes('health_bind_address = "0.0.0.0:8081"') ||
    !localGatewayConfig.includes("[openshell.gateway.auth]") ||
    !localGatewayConfig.includes("allow_unauthenticated_users = true") ||
    !localGatewayConfig.includes("[openshell.gateway.gateway_jwt]") ||
    !localGatewayConfig.includes(
      'signing_key_path = "/run/dataground-local/gateway-jwt/signing.pem"',
    ) ||
    !localGatewayConfig.includes(
      'public_key_path = "/run/dataground-local/gateway-jwt/public.pem"',
    ) ||
    !localGatewayConfig.includes('kid_path = "/run/dataground-local/gateway-jwt/kid"') ||
    !localGatewayConfig.includes(`gateway_id = "${localGatewayID}"`) ||
    !localGatewayConfig.includes(`sandbox_label = "${localGatewayID}"`) ||
    localGatewayConfig.includes("ttl_secs = 0") ||
    !localGatewayConfig.includes("enable_bind_mounts = false") ||
    localGatewayConfig.includes(":latest")
  ) {
    fail("the ordinary local gateway configuration is missing or unsafe");
  }
  if (
    !localCodexProfile.includes("id: dataground-codex-chatgpt") ||
    !localCodexProfile.includes("env_vars: [OPENAI_API_KEY]") ||
    !localCodexProfile.includes("env_vars: [CHATGPT_ACCOUNT_ID]") ||
    !localCodexProfile.includes("host: chatgpt.com") ||
    !localCodexProfile.includes("host: api.openai.com") ||
    !localCodexProfile.includes("host: auth.openai.com") ||
    !localCodexProfile.includes("host: ab.chatgpt.com") ||
    localCodexProfile.includes("refresh_token") ||
    localCodexProfile.includes("id_token") ||
    localCodexProfile.includes(":latest")
  ) {
    fail("the ordinary local Codex bridge profile is missing or unsafe");
  }
  if (
    !localCodexSmoke.includes("release.json") ||
    !localCodexSmoke.includes("release.images.workload") ||
    !localCodexSmoke.includes(
      "const model = smokeModel(process.env.DATAGROUND_CODEX_SMOKE_MODEL)",
    ) ||
    !localCodexSmoke.includes('base_url="https://chatgpt.com/backend-api/codex"') ||
    !localCodexSmoke.includes('env_key="OPENAI_API_KEY"') ||
    !localCodexSmoke.includes('"ChatGPT-Account-Id"="CHATGPT_ACCOUNT_ID"') ||
    !localCodexSmoke.includes("requires_openai_auth=false") ||
    !localCodexSmoke.includes("supports_websockets=false") ||
    !localCodexSmoke.includes('"--credential"') ||
    !localCodexSmoke.includes('"--no-auto-providers"') ||
    !localCodexSmoke.includes('"--no-keep"') ||
    !localCodexSmoke.includes('"read-only"') ||
    !localCodexSmoke.includes('"--ephemeral"') ||
    localCodexSmoke.includes(":latest")
  ) {
    fail("the ordinary local Codex smoke command is missing or unsafe");
  }
  if (
    packageJSON.scripts?.["openshell:local:up"] !== "node scripts/openshell-local.mjs up" ||
    packageJSON.scripts?.["openshell:local:down"] !== "node scripts/openshell-local.mjs down" ||
    packageJSON.scripts?.["openshell:local:codex-smoke"] !==
      "node scripts/openshell-codex-smoke.mjs" ||
    packageJSON.scripts?.["test:tools"] !== "node --test scripts/*.test.mjs" ||
    !packageJSON.scripts?.test?.includes("pnpm run test:tools")
  ) {
    fail("the ordinary local OpenShell lifecycle commands are missing or unsafe");
  }
}
