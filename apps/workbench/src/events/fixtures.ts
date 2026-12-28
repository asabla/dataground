import type { InvocationEvent, InvocationEventReference } from "./client";

export const replayReference = {
  invocationId: "inv_00000000000000000001",
  isolationDomainId: "iso_00000000000000000001",
} satisfies InvocationEventReference;

export function journalEvent(
  sequence: number,
  type = "lifecycle.started",
  fields: Partial<Omit<InvocationEvent, "sequence" | "type" | "id" | "schemaVersion">> = {},
): InvocationEvent {
  return {
    ...replayReference,
    actorId: "reference-runtime",
    correlationId: "correlation-fixture",
    id: `evt_${sequence.toString(36).padStart(20, "0")}`,
    occurredAt: "2026-08-14T12:00:00Z",
    recordedAt: "2026-08-14T12:00:00.001Z",
    payload: { message: "Reference runtime started." },
    revisionId: "rev_00000000000000000001",
    schemaVersion: "dataground.event/v1",
    sequence,
    serviceId: "svc_00000000000000000001",
    type,
    ...fields,
  };
}

export function eventFrame(event: InvocationEvent, lineEnding = "\n"): string {
  return [
    `id: ${event.sequence}`,
    `event: ${event.type}`,
    `data: ${JSON.stringify(event)}`,
    "",
    "",
  ].join(lineEnding);
}

export function journalPage(
  first: number,
  count: number,
  marker = "journal",
  scope: InvocationEventReference = replayReference,
): string {
  return Array.from({ length: count }, (_, index) => {
    const sequence = first + index;
    return eventFrame(
      journalEvent(sequence, "output.text.delta", {
        ...scope,
        source: "runtime",
        payload: { text: `${marker}-${sequence}` },
      }),
    );
  }).join("");
}
