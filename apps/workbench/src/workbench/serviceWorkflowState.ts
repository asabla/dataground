import type { ServiceAliasFailure, ServiceAliasResource } from "../aliases";
import {
  type PublishedServiceRevisionResource,
  resumeServiceRevision,
  type ServiceRevisionFailure,
  type ServiceRevisionHistoryResource,
  type ServiceRevisionListResult,
  type ServiceRevisionResource,
} from "../revisions";
import type { AgentServiceResource } from "../services";

export type ServiceSelectionTarget =
  | { kind: "route"; name: string; required: boolean }
  | { kind: "revision"; revisionId: string };

type SelectionRead = { target: ServiceSelectionTarget } & (
  | { kind: "idle" }
  | { kind: "loading"; request: AbortSignal }
  | { kind: "failed"; error: ServiceAliasFailure }
);

type RevisionListRead =
  | { kind: "idle" }
  | { kind: "loading" | "loading-more"; request: AbortSignal }
  | { kind: "failed"; error: ServiceRevisionFailure };

type LifecycleDecision =
  | { kind: "none" }
  | { kind: "retire"; revision: ServiceRevisionHistoryResource }
  | { kind: "withdraw"; alias: ServiceAliasResource };

type RevisionSelection = {
  openedRevision: ServiceRevisionResource | undefined;
  openedPublishedRevision: PublishedServiceRevisionResource | undefined;
};

type ServiceWorkflowState = RevisionSelection & {
  openedService: AgentServiceResource | undefined;
  openedAlias: ServiceAliasResource | undefined;
  observedAlias: ServiceAliasResource | undefined;
  selectionRead: SelectionRead;
  revisionListRead: RevisionListRead;
  revisionHistory: ServiceRevisionHistoryResource[];
  revisionListNextCursor: string | undefined;
  decision: LifecycleDecision;
  draftFormGeneration: number;
  draftCompleted: boolean;
};

export type ServiceSelectionResult =
  | (RevisionSelection & {
      kind: "selected";
      observedAlias: ServiceAliasResource | undefined;
      openedAlias: ServiceAliasResource | undefined;
      historyEntry: ServiceRevisionHistoryResource;
    })
  | {
      kind: "unavailable";
      error?: ServiceAliasFailure | undefined;
      historyEntry?: ServiceRevisionHistoryResource | undefined;
    };

export type ServiceWorkflowAction =
  | { type: "service-opened"; service: AgentServiceResource }
  | { type: "selection-started"; request: AbortSignal; target: ServiceSelectionTarget }
  | { type: "selection-finished"; request: AbortSignal; outcome: ServiceSelectionResult }
  | { type: "selection-cancelled"; request: AbortSignal }
  | { type: "history-started"; request: AbortSignal; cursor: string | undefined }
  | {
      type: "history-finished";
      request: AbortSignal;
      result: ServiceRevisionListResult;
      seedSelection: boolean;
    }
  | { type: "draft-started" }
  | { type: "draft-completed" }
  | { type: "draft-opened"; revision: ServiceRevisionResource }
  | { type: "route-for-invocation"; alias: ServiceAliasResource }
  | { type: "retirement-opened"; revision: ServiceRevisionHistoryResource }
  | { type: "withdrawal-opened"; alias: ServiceAliasResource }
  | { type: "route-withdrawn" }
  | { type: "revision-published"; revision: PublishedServiceRevisionResource }
  | { type: "revision-retired"; revision: ServiceRevisionHistoryResource };

const emptyRevision: RevisionSelection = {
  openedRevision: undefined,
  openedPublishedRevision: undefined,
};
const defaultTarget: ServiceSelectionTarget = { kind: "route", name: "stable", required: false };
const idleSelection: SelectionRead = { kind: "idle", target: defaultTarget };

export function createServiceWorkflowState(
  service: AgentServiceResource | undefined,
): ServiceWorkflowState {
  return {
    ...emptyRevision,
    openedService: service,
    openedAlias: undefined,
    observedAlias: undefined,
    selectionRead: idleSelection,
    revisionListRead: { kind: "idle" },
    revisionListNextCursor: undefined,
    revisionHistory: [],
    decision: { kind: "none" },
    draftFormGeneration: 0,
    draftCompleted: false,
  };
}

function mergeRevisionHistory(
  current: ServiceRevisionHistoryResource[],
  incoming: ServiceRevisionHistoryResource[],
) {
  const byID = new Map(current.map((revision) => [revision.metadata.id, revision]));
  for (const revision of incoming) {
    const previous = byID.get(revision.metadata.id);
    if (!previous || revision.metadata.version >= previous.metadata.version)
      byID.set(revision.metadata.id, revision);
  }
  return [...byID.values()].sort(
    (left, right) =>
      right.revisionNumber - left.revisionNumber ||
      right.metadata.id.localeCompare(left.metadata.id),
  );
}

export function reduceServiceWorkflow(
  state: ServiceWorkflowState,
  action: ServiceWorkflowAction,
): ServiceWorkflowState {
  switch (action.type) {
    case "service-opened":
      return {
        ...createServiceWorkflowState(action.service),
        draftFormGeneration: state.draftFormGeneration,
        draftCompleted: state.draftCompleted,
      };
    case "selection-started":
      return {
        ...state,
        ...(action.target.kind === "revision" ? emptyRevision : {}),
        openedAlias: undefined,
        observedAlias: undefined,
        selectionRead: { kind: "loading", target: action.target, request: action.request },
      };
    case "selection-cancelled":
      return state.selectionRead.kind === "loading" &&
        state.selectionRead.request === action.request
        ? { ...state, selectionRead: { kind: "idle", target: state.selectionRead.target } }
        : state;
    case "selection-finished": {
      if (state.selectionRead.kind !== "loading" || state.selectionRead.request !== action.request)
        return state;
      const { outcome } = action;
      const { target } = state.selectionRead;
      const revisionHistory = outcome.historyEntry
        ? mergeRevisionHistory(state.revisionHistory, [outcome.historyEntry])
        : state.revisionHistory;
      if (outcome.kind === "selected") {
        return {
          ...state,
          openedRevision: outcome.openedRevision,
          openedPublishedRevision: outcome.openedPublishedRevision,
          openedAlias: outcome.openedAlias,
          observedAlias: outcome.observedAlias,
          revisionHistory,
          selectionRead: { kind: "idle", target },
        };
      }
      return {
        ...state,
        revisionHistory,
        selectionRead: outcome.error
          ? { kind: "failed", error: outcome.error, target }
          : { kind: "idle", target },
      };
    }
    case "history-started":
      return {
        ...state,
        ...(action.cursor === undefined
          ? { revisionHistory: [], revisionListNextCursor: undefined }
          : {}),
        revisionListRead: {
          kind: action.cursor === undefined ? "loading" : "loading-more",
          request: action.request,
        },
      };
    case "history-finished": {
      const current = state.revisionListRead;
      if (
        (current.kind !== "loading" && current.kind !== "loading-more") ||
        current.request !== action.request
      )
        return state;
      if (!action.result.ok)
        return { ...state, revisionListRead: { kind: "failed", error: action.result.error } };
      const { items, nextCursor } = action.result.page;
      const latest = items[0];
      const seed = action.seedSelection && current.kind === "loading";
      const selection = seed && latest ? resumeServiceRevision(latest) : undefined;
      return {
        ...state,
        ...(seed
          ? {
              openedRevision: selection?.revision,
              openedPublishedRevision: selection?.publishedRevision,
            }
          : {}),
        revisionListRead: { kind: "idle" },
        revisionHistory: mergeRevisionHistory(state.revisionHistory, items),
        revisionListNextCursor: nextCursor,
      };
    }
    case "draft-started":
      return {
        ...state,
        ...emptyRevision,
        openedAlias: undefined,
        observedAlias: undefined,
        decision: { kind: "none" },
        selectionRead: idleSelection,
        draftFormGeneration: state.draftFormGeneration + (state.draftCompleted ? 1 : 0),
        draftCompleted: false,
      };
    case "draft-completed":
      return { ...state, draftCompleted: true };
    case "draft-opened":
      return {
        ...state,
        ...emptyRevision,
        openedRevision: action.revision,
        openedAlias: undefined,
        selectionRead: idleSelection,
        revisionListRead: { kind: "idle" },
        revisionHistory: mergeRevisionHistory(state.revisionHistory, [
          {
            ...action.revision,
            metadata: { ...action.revision.metadata },
            requiredCapabilities: [...action.revision.requiredCapabilities],
          },
        ]),
      };
    case "route-for-invocation":
      return { ...state, openedAlias: action.alias, observedAlias: action.alias };
    case "retirement-opened":
      return {
        ...state,
        selectionRead: idleSelection,
        decision: { kind: "retire", revision: action.revision },
      };
    case "withdrawal-opened":
      return {
        ...state,
        selectionRead: idleSelection,
        decision: { kind: "withdraw", alias: action.alias },
      };
    case "route-withdrawn":
      return {
        ...state,
        selectionRead: idleSelection,
        openedAlias: undefined,
        observedAlias: undefined,
      };
    case "revision-published":
      return {
        ...state,
        revisionListRead: { kind: "idle" },
        revisionHistory: mergeRevisionHistory(state.revisionHistory, [action.revision]),
      };
    case "revision-retired":
      return {
        ...state,
        revisionHistory: mergeRevisionHistory(state.revisionHistory, [action.revision]),
      };
  }
}
