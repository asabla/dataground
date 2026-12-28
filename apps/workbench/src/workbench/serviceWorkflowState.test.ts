import { expect, it } from "vitest";
import type { ServiceRevisionResource } from "../revisions";
import { createServiceWorkflowState, reduceServiceWorkflow } from "./serviceWorkflowState";

const draft: ServiceRevisionResource = {
  metadata: {
    createdAt: "2026-09-05T12:00:00Z",
    createdBy: "usr_00000000000000000001",
    generation: 1,
    id: "rev_00000000000000000001",
    isolationDomainId: "iso_00000000000000000001",
    updatedAt: "2026-09-05T12:00:00Z",
    version: 1,
  },
  revisionNumber: 1,
  requiredCapabilities: [],
  runtimeProfile: "reference/v1",
  serviceId: "svc_00000000000000000001",
  state: "draft",
};

it("ignores an earlier selection's cancellation and result", () => {
  const first = new AbortController().signal;
  const second = new AbortController().signal;
  const target = { kind: "revision", revisionId: draft.metadata.id } as const;
  const initial = createServiceWorkflowState(undefined);
  const pending = reduceServiceWorkflow(initial, {
    type: "selection-started",
    request: first,
    target,
  });
  const current = reduceServiceWorkflow(pending, {
    type: "selection-started",
    request: second,
    target,
  });
  expect(reduceServiceWorkflow(current, { type: "selection-cancelled", request: first })).toBe(
    current,
  );
  expect(
    reduceServiceWorkflow(current, {
      type: "selection-finished",
      request: first,
      outcome: { kind: "unavailable", historyEntry: draft },
    }),
  ).toBe(current);
});

it("ignores an earlier history request when the first page is retried", () => {
  const first = new AbortController().signal;
  const second = new AbortController().signal;
  const pending = reduceServiceWorkflow(createServiceWorkflowState(undefined), {
    type: "history-started",
    request: first,
    cursor: undefined,
  });
  const current = reduceServiceWorkflow(pending, {
    type: "history-started",
    request: second,
    cursor: undefined,
  });
  expect(
    reduceServiceWorkflow(current, {
      type: "history-finished",
      request: first,
      result: { ok: true, page: { items: [draft] } },
      seedSelection: true,
    }),
  ).toBe(current);
});

it("preserves an exact revision and its newer version when history arrives later", () => {
  const request = new AbortController().signal;
  const selection = new AbortController().signal;
  const currentDraft = { ...draft, metadata: { ...draft.metadata, version: 2 } };
  let state = reduceServiceWorkflow(createServiceWorkflowState(undefined), {
    type: "history-started",
    request,
    cursor: undefined,
  });
  state = reduceServiceWorkflow(state, {
    type: "selection-started",
    request: selection,
    target: { kind: "revision", revisionId: draft.metadata.id },
  });
  state = reduceServiceWorkflow(state, {
    type: "selection-finished",
    request: selection,
    outcome: {
      kind: "selected",
      openedRevision: currentDraft,
      openedPublishedRevision: undefined,
      observedAlias: undefined,
      openedAlias: undefined,
      historyEntry: currentDraft,
    },
  });
  const discovered = reduceServiceWorkflow(state, {
    type: "history-finished",
    request,
    result: { ok: true, page: { items: [draft], nextCursor: "next" } },
    seedSelection: false,
  });
  expect(discovered.openedRevision).toBe(currentDraft);
  expect(discovered.revisionHistory).toEqual([currentDraft]);
  expect(discovered.revisionListNextCursor).toBe("next");
});

it("starts a fresh form only after completing a draft", () => {
  const initial = createServiceWorkflowState(undefined);
  const unfinished = reduceServiceWorkflow(initial, { type: "draft-started" });
  expect(unfinished.draftFormGeneration).toBe(0);
  const completed = reduceServiceWorkflow(unfinished, { type: "draft-completed" });
  const fresh = reduceServiceWorkflow(completed, { type: "draft-started" });
  expect(fresh.draftFormGeneration).toBe(1);
  expect(fresh.draftCompleted).toBe(false);
  expect(reduceServiceWorkflow(fresh, { type: "draft-started" }).draftFormGeneration).toBe(1);
});
