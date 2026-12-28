const profiles = Object.freeze({
  codex: Object.freeze({
    imageRepository: "ghcr.io/asabla/dataground-codex-candidate",
    workflow: ".github/workflows/codex-compatibility.yml",
    buildJob: "native-sandbox",
    architectures: Object.freeze(["amd64", "arm64"]),
    user: "sandbox",
    labels: Object.freeze({
      "dataground.dev.codex-compatibility-source": "4c70bff480af37b1bf1a9b352b8341060fe55755",
    }),
  }),
  supervisor: Object.freeze({
    candidateProfile: "openshell-supervisor-candidate/v1",
    imageRepository: "ghcr.io/asabla/dataground-supervisor-candidate",
    workflow: ".github/workflows/openshell-supervisor-compatibility.yml",
    buildJob: "strict-landlock",
    architectures: Object.freeze(["arm64"]),
    user: "",
    labels: Object.freeze({
      "dataground.dev.supervisor-compatibility-source": "d556748771c41cbbd4e4dd7cd9030c798afe2b7d",
      "dataground.dev.supervisor-compatibility-patch":
        "5e97724dd9d9e7fad9abed8a46b9a4d6e06979119998c411daf34b2423056057",
    }),
  }),
  "codex-workspace": Object.freeze({
    candidateProfile: "openshell-codex-workspace-candidate/v1",
    sourceRevisionLabels: Object.freeze(["dataground.dev.workspace-source-revision"]),
    imageRepository: "ghcr.io/asabla/dataground-codex-candidate",
    workflow: ".github/workflows/codex-compatibility.yml",
    buildJob: "native-sandbox",
    architectures: Object.freeze(["amd64", "arm64"]),
    user: "sandbox",
    labels: Object.freeze({
      "dataground.dev.codex-compatibility-source": "4c70bff480af37b1bf1a9b352b8341060fe55755",
      "dataground.dev.workspace-source-contract": "dataground.workspace-source-materialization/v1",
    }),
  }),
  "codex-workspace-export": Object.freeze({
    candidateProfile: "openshell-codex-workspace-export-candidate/v1",
    sourceRevisionLabels: Object.freeze([
      "dataground.dev.workspace-source-revision",
      "dataground.dev.workspace-export-revision",
    ]),
    imageRepository: "ghcr.io/asabla/dataground-codex-candidate",
    workflow: ".github/workflows/codex-compatibility.yml",
    buildJob: "native-sandbox",
    architectures: Object.freeze(["amd64", "arm64"]),
    user: "sandbox",
    labels: Object.freeze({
      "dataground.dev.codex-compatibility-source": "4c70bff480af37b1bf1a9b352b8341060fe55755",
      "dataground.dev.workspace-source-contract": "dataground.workspace-source-materialization/v1",
      "dataground.dev.workspace-change-contract": "dataground.workspace-changes/v1",
      "dataground.dev.native-owner-contract": "dataground.native-owner/v1",
    }),
  }),
});

const release0114 = Object.freeze({
  ...profiles["codex-workspace-export"],
  architectures: Object.freeze(["amd64"]),
  requiredPublishSteps: Object.freeze([
    "Download the exact successful build artifact",
    "Verify and load the tested image",
    "Publish the exact candidate digest",
    "Attest the published candidate provenance",
  ]),
  requiredBuildSteps: Object.freeze([
    "Verify native commands and owned workspace export on OpenShell 0.1.14",
    "Package the exact tested image",
    "Upload the tested image archive",
  ]),
});

export function candidateProfile(candidate) {
  if (candidate === "codex-workspace-export-0114") return release0114;
  if (!Object.hasOwn(profiles, candidate)) throw new Error("Unknown candidate profile.");
  return profiles[candidate];
}

export function candidateImageConfiguration(config, candidate, sourceCommit) {
  const profile = candidateProfile(candidate);
  if (!config || typeof config !== "object" || Array.isArray(config)) return false;
  // Containerd omits an unset User. Explicit null or a named replacement is
  // different metadata; the Codex workload image must always name sandbox.
  const user = Object.hasOwn(config, "User") ? config.User : "";
  return (
    user === profile.user &&
    (profile !== release0114 ||
      !Object.hasOwn(config.Labels ?? {}, "dataground.dev.process-owner-fixture")) &&
    config.Labels?.["org.opencontainers.image.source"] === "https://github.com/asabla/dataground" &&
    config.Labels?.["dataground.dev.certification-eligible"] === "false" &&
    (profile.sourceRevisionLabels ?? []).every(
      (label) =>
        /^[a-f0-9]{40}$/.test(sourceCommit ?? "") && config.Labels?.[label] === sourceCommit,
    ) &&
    Object.entries(profile.labels).every(([key, value]) => config.Labels?.[key] === value)
  );
}
