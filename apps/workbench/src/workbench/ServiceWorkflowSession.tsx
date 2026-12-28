import { Button } from "@dataground/ui";
import { useCallback, useEffect, useId, useReducer, useRef, useState } from "react";
import {
  isServiceAliasRoutedToRevision,
  readServiceAlias,
  type ServiceAliasResource,
} from "../aliases";
import { ServiceAliasWithdrawWorkflow } from "../aliases/ServiceAliasWithdrawWorkflow";
import { ServiceRouteDiscovery } from "../aliases/ServiceRouteDiscovery";
import type { DataGroundClient } from "../contracts/client";
import type { RunLocation } from "../invocations/navigation";
import {
  listServiceRevisions,
  type PublishedServiceRevisionResource,
  readServiceRevision,
  resumeServiceRevision,
  ServiceRevisionDraftWorkflow,
  ServiceRevisionHistoryWorkflow,
  type ServiceRevisionResource,
} from "../revisions";
import { ServiceRevisionRetireWorkflow } from "../revisions/ServiceRevisionRetireWorkflow";
import { AgentServiceCreateWorkflow, type AgentServiceResource } from "../services";
import type { ServiceTab, WorkbenchView } from "./navigation";

import { RetainedServiceCommands } from "./RetainedServiceCommands";
import { ServiceWorkbenchView } from "./ServiceWorkbenchView";
import {
  createServiceWorkflowState,
  reduceServiceWorkflow,
  type ServiceSelectionResult,
  type ServiceSelectionTarget,
} from "./serviceWorkflowState";

type WorkflowStageIndex = 0 | 1 | 2 | 3 | 4;

const workflowSteps = [
  { label: "Purpose", shortLabel: "Create service" },
  { label: "Runtime & access", shortLabel: "Create revision" },
  { label: "Review", shortLabel: "Publish revision" },
  { label: "Route", shortLabel: "Assign alias" },
  { label: "Run", shortLabel: "Start interaction" },
] as const;

function stageIndex(
  service?: AgentServiceResource,
  revision?: ServiceRevisionResource,
  publication?: PublishedServiceRevisionResource,
  alias?: ServiceAliasResource,
): WorkflowStageIndex {
  if (alias) return 4;
  if (publication) return 3;
  if (revision) return 2;
  if (service) return 1;
  return 0;
}

type ServiceReadOwner = { current: AbortController | undefined };

function cancelServiceRead(owner: ServiceReadOwner) {
  const request = owner.current;
  owner.current = undefined;
  request?.abort();
}

function beginServiceRead(owner: ServiceReadOwner) {
  cancelServiceRead(owner);
  const controller = new AbortController();
  owner.current = controller;
  return controller.signal;
}

interface ServiceWorkflowSessionProps {
  selectedTab?: ServiceTab | undefined;
  revisionLocation?: { revisionId?: string | undefined } | undefined;
  onRevisionNavigate: (revisionId: string | undefined, tab: ServiceTab) => void;
  runLocation?: RunLocation | undefined;
  onRunNavigate: (location: RunLocation) => void;
  client: DataGroundClient;
  isolationDomainId: string;
  initialService?: AgentServiceResource | undefined;
  active: boolean;
  view: WorkbenchView;
  onNavigate: (view: WorkbenchView, tab?: ServiceTab) => void;
  onOpenWorkspace?: (() => void) | undefined;
  onServiceOpened: (service: AgentServiceResource) => void;
}

export function ServiceWorkflowSession({
  client,
  isolationDomainId,
  selectedTab,
  revisionLocation,
  onRevisionNavigate,
  runLocation,
  onRunNavigate,
  initialService,
  active,
  view,
  onNavigate,
  onOpenWorkspace,
  onServiceOpened,
}: ServiceWorkflowSessionProps) {
  const [runRefreshGeneration, setRunRefreshGeneration] = useState(0);
  const [routeRefreshGeneration, setRouteRefreshGeneration] = useState(0);
  const [retainedTab, setRetainedTab] = useState<ServiceTab>("build");
  const tab = selectedTab ?? retainedTab;
  useEffect(() => {
    if (selectedTab) setRetainedTab(selectedTab);
  }, [selectedTab]);
  const selectTab = (next: ServiceTab) =>
    onNavigate(next === "runs" ? "interactions" : "workflow", next);
  const headingPrefix = useId();
  const revisionHistoryTitle = `${headingPrefix}-revisions`;
  const [initialResource] = useState(initialService);
  const [state, dispatch] = useReducer(
    reduceServiceWorkflow,
    initialService,
    createServiceWorkflowState,
  );
  const {
    openedService,
    openedAlias,
    openedRevision,
    openedPublishedRevision,
    observedAlias,
    revisionHistory,
    revisionListNextCursor,
    draftFormGeneration,
    selectionRead,
    revisionListRead,
    decision,
  } = state;
  const retirementRevision = decision.kind === "retire" ? decision.revision : undefined;
  const withdrawalAlias = decision.kind === "withdraw" ? decision.alias : undefined;
  const aliasReadTarget = selectionRead.target;
  const aliasReadLoading = selectionRead.kind === "loading";
  const aliasReadError = selectionRead.kind === "failed" ? selectionRead.error : undefined;
  const revisionListLoading = revisionListRead.kind === "loading";
  const revisionListLoadingMore = revisionListRead.kind === "loading-more";
  const revisionListError = revisionListRead.kind === "failed" ? revisionListRead.error : undefined;
  const pageContent = useRef<HTMLDivElement>(null);
  const wasActive = useRef(false);
  useEffect(() => {
    if (active && !wasActive.current)
      pageContent.current
        ?.querySelector<HTMLElement>(`[data-workbench-heading="${view}"]`)
        ?.focus();
    wasActive.current = active;
  }, [active, view]);
  const previousTab = useRef(tab);
  useEffect(() => {
    if (active && previousTab.current !== tab) {
      pageContent.current
        ?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')
        ?.focus();
    }
    previousTab.current = tab;
  }, [active, tab]);
  const selectionOwner = useRef<AbortController | undefined>(undefined);
  const historyOwner = useRef<AbortController | undefined>(undefined);
  // Only an untouched session can take its initial selection from discovery.
  const selectionGeneration = useRef(0);
  const linkedRevision = useRef(revisionLocation?.revisionId);
  if (active) linkedRevision.current = revisionLocation?.revisionId;

  const startSelection = useCallback((target: ServiceSelectionTarget) => {
    selectionGeneration.current++;
    const request = beginServiceRead(selectionOwner);
    dispatch({ type: "selection-started", request, target });
    return request;
  }, []);

  const finishSelection = useCallback((request: AbortSignal, outcome: ServiceSelectionResult) => {
    if (selectionOwner.current?.signal !== request) return;
    selectionOwner.current = undefined;
    dispatch({ type: "selection-finished", request, outcome });
  }, []);

  const loadObservedAlias = useCallback(
    async (service: AgentServiceResource, name = "stable", required = false) => {
      const request = startSelection({ kind: "route", name, required });
      const scope = {
        isolationDomainId: service.metadata.isolationDomainId,
        serviceId: service.metadata.id,
      };
      const result = await readServiceAlias(client, scope, name, request);
      if (request.aborted) return;
      if (!result.ok) {
        finishSelection(request, { kind: "unavailable", error: result.error });
        return;
      }
      if (!result.alias) {
        finishSelection(request, {
          kind: "unavailable",
          error: required
            ? {
                code: "WORKBENCH_ROUTE_NOT_FOUND",
                message:
                  "This route is no longer active. Refresh service routes to choose another route.",
                retryable: false,
              }
            : undefined,
        });
        return;
      }
      const exact = await readServiceRevision(
        client,
        { ...scope, revisionId: result.alias.revisionId },
        request,
      );
      if (request.aborted) return;
      if (!exact.ok) {
        finishSelection(request, { kind: "unavailable", error: exact.error });
        return;
      }
      const selection = resumeServiceRevision(exact.revision);
      if (
        !selection.publishedRevision ||
        !isServiceAliasRoutedToRevision(result.alias, selection.publishedRevision)
      ) {
        finishSelection(request, {
          kind: "unavailable",
          error: {
            code: "WORKBENCH_ROUTE_REVISION_UNAVAILABLE",
            message:
              "The route does not resolve to a published revision. Refresh service routes before continuing.",
            retryable: false,
          },
        });
        return;
      }
      finishSelection(request, {
        kind: "selected",
        openedRevision: selection.revision,
        openedPublishedRevision: selection.publishedRevision,
        historyEntry: exact.revision,
        observedAlias: result.alias,
        openedAlias: result.alias,
      });
    },
    [client, startSelection, finishSelection],
  );

  const openServiceRevision = useCallback(
    async (service: AgentServiceResource, revisionId: string) => {
      const request = startSelection({ kind: "revision", revisionId });
      const scope = {
        isolationDomainId: service.metadata.isolationDomainId,
        serviceId: service.metadata.id,
      };
      const exact = await readServiceRevision(client, { ...scope, revisionId }, request);
      if (request.aborted) return;
      if (!exact.ok) {
        finishSelection(request, { kind: "unavailable", error: exact.error });
        return;
      }
      const selection = resumeServiceRevision(exact.revision);
      if (!selection.revision) {
        finishSelection(request, {
          kind: "unavailable",
          historyEntry: exact.revision,
          error: {
            code: "WORKBENCH_REVISION_RETIRED",
            message:
              "This revision has retired. Create a new revision to change the service definition.",
            retryable: false,
          },
        });
        return;
      }
      // The selected publication is the routing target. The current alias
      // supplies only the assignment version precondition.
      let observedAlias: ServiceAliasResource | undefined;
      if (selection.publishedRevision) {
        const route = await readServiceAlias(client, scope, "stable", request);
        if (request.aborted) return;
        if (!route.ok) {
          finishSelection(request, { kind: "unavailable", error: route.error });
          return;
        }
        observedAlias = route.alias;
      }
      finishSelection(request, {
        kind: "selected",
        openedRevision: selection.revision,
        openedPublishedRevision: selection.publishedRevision,
        historyEntry: exact.revision,
        observedAlias,
        openedAlias: undefined,
      });
    },
    [client, startSelection, finishSelection],
  );

  useEffect(() => {
    if (!openedService || !active || !revisionLocation?.revisionId) return;
    void openServiceRevision(openedService, revisionLocation.revisionId);
    const request = selectionOwner.current?.signal;
    return () => {
      if (request && selectionOwner.current?.signal === request) {
        cancelServiceRead(selectionOwner);
        dispatch({ type: "selection-cancelled", request });
      }
    };
  }, [active, openedService, openServiceRevision, revisionLocation?.revisionId]);

  const selectRevision = (revisionId: string, nextTab: ServiceTab) => {
    selectionGeneration.current++;
    onRevisionNavigate(revisionId, nextTab);
    if (revisionLocation?.revisionId === revisionId && openedService)
      void openServiceRevision(openedService, revisionId);
  };

  const loadRevisionPage = useCallback(
    async (service: AgentServiceResource, cursor?: string) => {
      const request = beginServiceRead(historyOwner);
      dispatch({ type: "history-started", request, cursor });
      const result = await listServiceRevisions(
        client,
        isolationDomainId,
        service.metadata.id,
        cursor,
        request,
      );
      if (request.aborted) return;
      historyOwner.current = undefined;
      const seedSelection =
        cursor === undefined && selectionGeneration.current === 0 && !linkedRevision.current;
      dispatch({ type: "history-finished", request, result, seedSelection });
      if (result.ok && seedSelection) void loadObservedAlias(service);
    },
    [client, isolationDomainId, loadObservedAlias],
  );

  useEffect(
    () => () => {
      cancelServiceRead(selectionOwner);
      cancelServiceRead(historyOwner);
    },
    [],
  );

  const currentStage = stageIndex(
    openedService,
    openedRevision,
    openedPublishedRevision,
    openedAlias,
  );
  const commandFocusKey = `${currentStage}/${draftFormGeneration}`;
  const previousCommand = useRef(commandFocusKey);
  useEffect(() => {
    const changed = previousCommand.current !== commandFocusKey;
    previousCommand.current = commandFocusKey;
    if (!changed || !active || document.activeElement !== document.body) return;
    const heading = Array.from(
      pageContent.current?.querySelectorAll<HTMLElement>("[data-command-heading]") ?? [],
    ).find((element) => !element.closest("[hidden], [inert]"));
    heading?.focus();
    // A command transition can remove its initiating button. Restore focus only
    // when no remaining control has it, including a fresh draft in the same stage.
  }, [active, commandFocusKey]);

  const openService = (service: AgentServiceResource, reset = false) => {
    if (!reset && openedService?.metadata.id === service.metadata.id) {
      onNavigate("workflow");
      return;
    }
    cancelServiceRead(selectionOwner);
    cancelServiceRead(historyOwner);
    selectionGeneration.current = 0;
    dispatch({ type: "service-opened", service });
    onNavigate("workflow");
    void loadRevisionPage(service);
    // Closing a lifecycle decision explicitly reconciles the current context.
    // Preserve an exact linked revision; otherwise discover the current route.
    if (revisionLocation?.revisionId)
      void openServiceRevision(service, revisionLocation.revisionId);
  };

  useEffect(() => {
    if (initialResource) void loadRevisionPage(initialResource);
  }, [initialResource, loadRevisionPage]);

  const startServiceRevision = () => {
    selectionGeneration.current++;
    onRevisionNavigate(undefined, "build");
    cancelServiceRead(selectionOwner);
    dispatch({ type: "draft-started" });
  };

  const openDraftRevision = (revision: ServiceRevisionResource) => {
    selectionGeneration.current++;
    onRevisionNavigate(revision.metadata.id, "build");
    cancelServiceRead(selectionOwner);
    cancelServiceRead(historyOwner);
    dispatch({ type: "draft-opened", revision });
  };

  const assignPublishedRevision = (revision: PublishedServiceRevisionResource) => {
    selectRevision(revision.metadata.id, "deployments");
  };

  const composeAliasInvocation = (alias: ServiceAliasResource) => {
    selectTab("runs");
    dispatch({ type: "route-for-invocation", alias });
  };

  const historyPanel = (
    <>
      {openedService && (
        <ServiceRevisionHistoryWorkflow
          titleId={revisionHistoryTitle}
          client={client}
          isolationDomainId={isolationDomainId}
          serviceId={openedService.metadata.id}
          error={revisionListError}
          isLoading={revisionListLoading}
          isLoadingMore={revisionListLoadingMore}
          nextCursor={revisionListNextCursor}
          onLoadMore={() =>
            revisionListNextCursor && void loadRevisionPage(openedService, revisionListNextCursor)
          }
          onRetry={() => void loadRevisionPage(openedService)}
          onCreate={retirementRevision || withdrawalAlias ? undefined : startServiceRevision}
          onOpen={
            retirementRevision || withdrawalAlias
              ? undefined
              : (revision) => {
                  selectRevision(
                    revision.metadata.id,
                    revision.state === "published" ? "deployments" : "build",
                  );
                }
          }
          onRetire={
            retirementRevision || withdrawalAlias
              ? undefined
              : (revision) => {
                  cancelServiceRead(selectionOwner);
                  dispatch({ type: "retirement-opened", revision });
                  selectTab("versions");
                }
          }
          revisions={revisionHistory}
        />
      )}
    </>
  );
  const routesPanel = (
    <>
      {openedService && !retirementRevision && !withdrawalAlias && (
        <ServiceRouteDiscovery
          refreshGeneration={routeRefreshGeneration}
          revisionNumbers={
            new Map(
              revisionHistory.map((revision) => [revision.metadata.id, revision.revisionNumber]),
            )
          }
          client={client}
          scope={{ isolationDomainId, serviceId: openedService.metadata.id }}
          canWithdraw
          onWithdraw={(alias) => {
            cancelServiceRead(selectionOwner);
            dispatch({ type: "withdrawal-opened", alias });
            selectTab("deployments");
          }}
          onSelect={
            revisionListLoading || revisionListError
              ? undefined
              : (alias) => {
                  selectTab("runs");
                  void loadObservedAlias(openedService, alias.name, true);
                }
          }
        />
      )}
    </>
  );
  const withdrawalPanel = (
    <>
      {withdrawalAlias &&
      openedService &&
      withdrawalAlias.metadata.isolationDomainId === isolationDomainId &&
      withdrawalAlias.serviceId === openedService.metadata.id ? (
        <ServiceAliasWithdrawWorkflow
          compact
          serviceName={openedService.name}
          alias={withdrawalAlias}
          canWithdraw
          client={client}
          onClose={() => {
            openService(openedService, true);
            selectTab("deployments");
          }}
          onWithdrawn={() => {
            cancelServiceRead(selectionOwner);
            dispatch({ type: "route-withdrawn" });
          }}
        />
      ) : null}
    </>
  );
  const retirementPanel = (
    <>
      {retirementRevision &&
        openedService &&
        retirementRevision.metadata.isolationDomainId === isolationDomainId &&
        retirementRevision.serviceId === openedService.metadata.id && (
          <ServiceRevisionRetireWorkflow
            compact
            serviceName={openedService.name}
            key={`${retirementRevision.metadata.id}/${retirementRevision.metadata.version}`}
            client={client}
            revision={retirementRevision}
            canRetire
            onClose={() => {
              openService(openedService, true);
              selectTab("versions");
            }}
            onRetired={(revision) => dispatch({ type: "revision-retired", revision })}
          />
        )}
    </>
  );
  const readStatus = (
    <>
      {openedService && aliasReadLoading && (
        <section aria-busy="true" className="workbench-empty">
          <span aria-hidden="true" className="workbench-empty__mark">
            ◇
          </span>
          <h2>
            {aliasReadTarget.kind === "revision"
              ? "Loading service revision"
              : `Loading ${aliasReadTarget.name} route`}
          </h2>
          <p>
            {aliasReadTarget.kind === "revision"
              ? "Reading the selected revision and its current route preconditions."
              : "Reading the exact alias state before routing or invoking this service."}
          </p>
        </section>
      )}
      {openedService && aliasReadError && (
        <section className="workbench-inline-error" role="alert">
          <p>{aliasReadError.message}</p>
          <Button
            onPress={() =>
              aliasReadTarget.kind === "revision"
                ? void openServiceRevision(openedService, aliasReadTarget.revisionId)
                : void loadObservedAlias(
                    openedService,
                    aliasReadTarget.name,
                    aliasReadTarget.required,
                  )
            }
            variant="quiet"
          >
            {aliasReadTarget.kind === "revision" ? "Retry revision read" : "Retry route discovery"}
          </Button>
        </section>
      )}
    </>
  );
  const commandsAvailable = !(
    (active &&
      revisionLocation?.revisionId &&
      (aliasReadTarget.kind !== "revision" ||
        revisionLocation.revisionId !== aliasReadTarget.revisionId)) ||
    (openedService && revisionHistory.length === 0 && (revisionListLoading || revisionListError)) ||
    retirementRevision ||
    withdrawalAlias ||
    (openedService && (aliasReadLoading || aliasReadError))
  );

  const retainedCommands = (
    kind: "publication" | "route" | "invocation",
    stage: WorkflowStageIndex,
  ) =>
    openedService && (
      <RetainedServiceCommands
        kind={kind}
        active={
          active &&
          view === "workflow" &&
          tab === (kind === "publication" ? "build" : kind === "route" ? "deployments" : "runs")
        }
        client={client}
        service={openedService}
        isolationDomainId={isolationDomainId}
        enabled={currentStage === stage && commandsAvailable}
        revision={openedRevision}
        publication={openedPublishedRevision}
        alias={openedAlias}
        observedAlias={observedAlias}
        onAssignAlias={assignPublishedRevision}
        onComposeInvocation={composeAliasInvocation}
        onAliasAssigned={(alias) => {
          if (
            alias.metadata.isolationDomainId === isolationDomainId &&
            alias.serviceId === openedService.metadata.id
          )
            setRouteRefreshGeneration((v) => v + 1);
        }}
        onPublished={(revision) => {
          if (
            revision.metadata.isolationDomainId !== isolationDomainId ||
            revision.serviceId !== openedService.metadata.id
          )
            return;
          cancelServiceRead(historyOwner);
          dispatch({ type: "revision-published", revision });
        }}
        onInvocationCreated={(reference) => {
          if (reference.isolationDomainId === isolationDomainId)
            setRunRefreshGeneration((v) => v + 1);
        }}
        onOpenInvocation={(reference) => onRunNavigate({ invocationId: reference.invocationId })}
      />
    );

  if (openedService) {
    return (
      <div ref={pageContent}>
        <ServiceWorkbenchView
          active={active}
          runRefreshGeneration={runRefreshGeneration}
          runLocation={runLocation}
          onRunNavigate={onRunNavigate}
          client={client}
          isolationDomainId={isolationDomainId}
          view={view}
          tab={tab}
          commandTab={currentStage <= 2 ? "build" : currentStage === 3 ? "deployments" : "runs"}
          nextAction={workflowSteps[currentStage].shortLabel}
          openedService={openedService}
          openedRevision={openedRevision}
          selectedHistory={
            revisionHistory.find(
              (revision) => revision.metadata.id === openedRevision?.metadata.id,
            ) ??
            openedPublishedRevision ??
            openedRevision
          }
          openedAlias={openedAlias}
          retirementRevision={retirementRevision}
          withdrawalAlias={withdrawalAlias}
          revisionListLoading={revisionListLoading}
          revisionListError={revisionListError}
          aliasReadLoading={aliasReadLoading}
          aliasReadError={aliasReadError}
          readStatus={readStatus}
          publicationContent={retainedCommands("publication", 2)}
          routingContent={retainedCommands("route", 3)}
          invocationContent={retainedCommands("invocation", 4)}
          draftActive={currentStage === 1 && commandsAvailable}
          draftContent={
            <ServiceRevisionDraftWorkflow
              key={draftFormGeneration}
              compact
              canCreateRevision
              client={client}
              isolationDomainId={isolationDomainId}
              serviceId={openedService.metadata.id}
              onRevisionCreated={() => dispatch({ type: "draft-completed" })}
              onOpenRevision={openDraftRevision}
            />
          }
          historyPanel={historyPanel}
          routesPanel={routesPanel}
          withdrawalPanel={withdrawalPanel}
          retirementPanel={retirementPanel}
          selectTab={selectTab}
          backLabel={onOpenWorkspace ? "Back to workspace" : undefined}
          onBack={onOpenWorkspace ?? (() => onNavigate("services"))}
          onCreateRevision={startServiceRevision}
        />
      </div>
    );
  }
  return (
    <div ref={pageContent}>
      <section aria-labelledby={`${headingPrefix}-workflow`}>
        <header className="workbench-page-heading workbench-page-heading--compact">
          <div>
            <p className="workbench-breadcrumb">Agents / New service</p>
            <h1 id={`${headingPrefix}-workflow`} data-workbench-heading="workflow" tabIndex={-1}>
              Create an agent service
            </h1>
            <p>Give the service a name, then configure its first revision.</p>
          </div>
          <Button onPress={() => onNavigate("services")} variant="quiet">
            Back to services
          </Button>
        </header>
        <AgentServiceCreateWorkflow
          compact
          canCreate={active}
          client={client}
          isolationDomainId={isolationDomainId}
          onOpenService={(service) => {
            openService(service);
            onServiceOpened(service);
          }}
        />
      </section>
    </div>
  );
}
