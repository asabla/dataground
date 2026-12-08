import { isRunTab, type RunTab } from "../invocations/navigation";

export type WorkbenchView =
  | "interactions"
  | "services"
  | "workflow"
  | "artifacts"
  | "home"
  | "search"
  | "workspaces";
export type ServiceTab = "overview" | "build" | "versions" | "deployments" | "runs";

export function isServiceTab(value: string): value is ServiceTab {
  return ["overview", "build", "versions", "deployments", "runs"].includes(value);
}

export interface WorkbenchRoute {
  isolationDomainId: string;
  view: WorkbenchView;
  workspaceId?: string | undefined;
  serviceId?: string | undefined;
  revisionId?: string | undefined;
  invocationId?: string | undefined;
  runTab?: RunTab | undefined;
  artifactId?: string | undefined;
  serviceTab?: Exclude<ServiceTab, "build" | "runs"> | undefined;
}

const workspacePattern = /^wsp_[0-9a-z]{20,32}$/u;
const revisionPattern = /^rev_[0-9a-z]{20,32}$/u;
const scopePattern = /^iso_[0-9a-z]{20,32}$/u;
const invocationPattern = /^inv_[0-9a-z]{20,32}$/u;
const artifactPattern = /^art_[0-9a-z]{20,32}$/u;
const servicePattern = /^svc_[0-9a-z]{20,32}$/u;

// Only resource identities and closed view names belong in navigation. Forms,
// command attempts, filters and result contents stay in the connected session.
export function routeHash(route: WorkbenchRoute): string {
  if (
    ((route.view === "artifacts" ||
      route.view === "home" ||
      route.view === "workspaces" ||
      route.view === "search") &&
      (route.serviceId !== undefined ||
        route.revisionId !== undefined ||
        route.invocationId !== undefined ||
        route.artifactId !== undefined ||
        route.serviceTab !== undefined ||
        route.runTab !== undefined)) ||
    (route.workspaceId !== undefined &&
      (route.view !== "workspaces" || !workspacePattern.test(route.workspaceId))) ||
    !scopePattern.test(route.isolationDomainId) ||
    (route.serviceId !== undefined && !servicePattern.test(route.serviceId)) ||
    (route.revisionId !== undefined &&
      (!revisionPattern.test(route.revisionId) ||
        !route.serviceId ||
        route.view !== "workflow" ||
        !!route.invocationId)) ||
    (route.invocationId !== undefined &&
      (!invocationPattern.test(route.invocationId) ||
        !route.serviceId ||
        route.view !== "interactions")) ||
    (route.runTab !== undefined && (!route.invocationId || !isRunTab(route.runTab))) ||
    (route.artifactId !== undefined &&
      (!route.invocationId || !artifactPattern.test(route.artifactId)))
  ) {
    throw new Error("Invalid workbench route");
  }
  if (route.view === "workspaces")
    return `#/scopes/${route.isolationDomainId}/workspaces${route.workspaceId ? `/${route.workspaceId}` : ""}`;
  if (route.view === "home") return `#/scopes/${route.isolationDomainId}/home`;
  if (route.view === "search") return `#/scopes/${route.isolationDomainId}/search`;
  if (route.view === "artifacts") return `#/scopes/${route.isolationDomainId}/artifacts`;
  const root = `#/scopes/${route.isolationDomainId}/agents`;
  if (route.view === "services") return root;
  if (route.serviceId) {
    if (route.invocationId)
      return `${root}/${route.serviceId}/runs/${route.invocationId}/${route.runTab ?? "activity"}${route.artifactId ? `/artifacts/${route.artifactId}` : ""}`;
    return `${root}/${route.serviceId}/${route.view === "interactions" ? "runs" : (route.serviceTab ?? "build")}${route.revisionId ? `/revisions/${route.revisionId}` : ""}`;
  }
  return `${root}/${route.view === "workflow" ? "new" : "runs"}`;
}

export function parseRoute(hash: string, isolationDomainId: string): WorkbenchRoute | undefined {
  if (!scopePattern.test(isolationDomainId)) return undefined;
  if (hash === "" || hash === "#") return { isolationDomainId, view: "services" };
  if (hash === `#/scopes/${isolationDomainId}/artifacts`)
    return { isolationDomainId, view: "artifacts" };
  if (hash === `#/scopes/${isolationDomainId}/home`) return { isolationDomainId, view: "home" };
  if (hash === `#/scopes/${isolationDomainId}/search`) return { isolationDomainId, view: "search" };
  const workspaceRoot = `#/scopes/${isolationDomainId}/workspaces`;
  if (hash === workspaceRoot) return { isolationDomainId, view: "workspaces" };
  if (hash.startsWith(`${workspaceRoot}/`)) {
    const workspaceId = hash.slice(workspaceRoot.length + 1);
    return workspacePattern.test(workspaceId)
      ? { isolationDomainId, view: "workspaces", workspaceId }
      : undefined;
  }
  const root = `#/scopes/${isolationDomainId}/agents`;
  if (hash === root) return { isolationDomainId, view: "services" };
  if (hash === `${root}/new`) return { isolationDomainId, view: "workflow" };
  if (hash === `${root}/runs`) return { isolationDomainId, view: "interactions" };
  if (!hash.startsWith(`${root}/`)) return undefined;
  const [serviceId, tab, invocationId, runTab, resourceType, artifactId, extra] = hash
    .slice(root.length + 1)
    .split("/");
  if (
    serviceId &&
    servicePattern.test(serviceId) &&
    tab &&
    isServiceTab(tab) &&
    tab !== "runs" &&
    invocationId === "revisions" &&
    runTab &&
    revisionPattern.test(runTab) &&
    resourceType === undefined
  ) {
    return {
      isolationDomainId,
      serviceId,
      view: "workflow",
      revisionId: runTab,
      ...(tab === "build" ? {} : { serviceTab: tab }),
    };
  }
  if (
    serviceId &&
    servicePattern.test(serviceId) &&
    tab === "runs" &&
    invocationId &&
    invocationPattern.test(invocationId) &&
    runTab &&
    isRunTab(runTab) &&
    extra === undefined &&
    ((resourceType === undefined && artifactId === undefined) ||
      (resourceType === "artifacts" &&
        artifactId !== undefined &&
        artifactPattern.test(artifactId)))
  ) {
    return {
      isolationDomainId,
      serviceId,
      view: "interactions",
      invocationId,
      ...(runTab === "activity" ? {} : { runTab }),
      ...(artifactId ? { artifactId } : {}),
    };
  }
  if (
    !serviceId ||
    !servicePattern.test(serviceId) ||
    invocationId !== undefined ||
    !tab ||
    !isServiceTab(tab)
  )
    return undefined;
  return {
    isolationDomainId,
    serviceId,
    view: tab === "runs" ? "interactions" : "workflow",
    ...(tab === "build" || tab === "runs" ? {} : { serviceTab: tab }),
  };
}
