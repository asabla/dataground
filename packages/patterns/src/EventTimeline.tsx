import { Button, DataTable, StatusBadge, type StatusTone } from "@dataground/ui";
import { useId } from "react";

export interface TimelineEvent {
  actorId: string;
  correlationId: string;
  id: string;
  invocationId: string;
  isolationDomainId: string;
  occurredAt: string;
  payload: Record<string, unknown>;
  recordedAt: string;
  revisionId: string;
  schemaVersion: string;
  source?: "platform" | "runtime";
  sequence: number;
  serviceId: string;
  type: string;
}

export interface TimelineReference {
  invocationId: string;
  isolationDomainId: string;
}

export interface TimelineArtifactReference extends TimelineReference {
  artifactId: string;
}

export interface TimelineQuestionReference extends TimelineReference {
  questionId: string;
}

export interface TimelineApprovalReference extends TimelineReference {
  approvalId: string;
}

export interface TimelineError {
  correlationId?: string;
  message: string;
  retryable: boolean;
}

export type TimelineConnectionState = "current" | "degraded" | "loading";

export interface EventTimelineProps {
  compact?: boolean | undefined;
  onInspectEvent?: ((event: TimelineEvent) => void) | undefined;
  connectionState: TimelineConnectionState;
  error?: TimelineError | undefined;
  events: readonly TimelineEvent[];
  hiddenEventCount?: number;
  hasMore?: boolean | undefined;
  isReplaying?: boolean;
  onInspectQuestion?: ((reference: TimelineQuestionReference) => void) | undefined;
  onInspectApproval?: ((reference: TimelineApprovalReference) => void) | undefined;
  onInspectArtifact?: ((reference: TimelineArtifactReference) => void) | undefined;
  onReplay?: () => void;
  reference: TimelineReference;
}

interface EventPresentation {
  detail: string;
  label: string;
  tone: StatusTone;
}

const MAX_PREVIEW_LENGTH = 480;
const approvalIdPattern = /^apr_[0-9a-z]{20,32}$/u;
const artifactIdPattern = /^art_[0-9a-z]{20,32}$/u;

function replaceUnsafeControls(value: string): string {
  return Array.from(value, (character) => {
    const codePoint = character.codePointAt(0) ?? 0;
    return codePoint <= 8 ||
      codePoint === 11 ||
      codePoint === 12 ||
      (codePoint >= 14 && codePoint <= 31) ||
      (codePoint >= 127 && codePoint <= 159)
      ? "�"
      : character;
  }).join("");
}

function boundedText(value: unknown, fallback: string): string {
  if (typeof value !== "string" || value.trim() === "") {
    return fallback;
  }
  const normalized = replaceUnsafeControls(value).replaceAll(/\s+/gu, " ").trim();
  return normalized.length > MAX_PREVIEW_LENGTH
    ? `${normalized.slice(0, MAX_PREVIEW_LENGTH)}…`
    : normalized;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function boundedNumber(value: unknown): string | undefined {
  return typeof value === "number" && Number.isFinite(value) ? String(value) : undefined;
}

export function presentTimelineEvent(event: TimelineEvent): EventPresentation {
  if (event.source === "runtime" && event.type.startsWith("lifecycle.")) {
    switch (event.type) {
      case "lifecycle.started":
        return {
          label: "Runtime turn started",
          detail: "The runtime began processing a turn.",
          tone: "active",
        };
      case "lifecycle.waiting":
        return {
          label: "Runtime turn waiting",
          detail: "The runtime is waiting for an external response.",
          tone: "waiting",
        };
      case "lifecycle.succeeded":
        return {
          label: "Runtime turn completed",
          detail:
            "The runtime reported completion. Output validation and platform finalization may still be pending.",
          tone: "active",
        };
      case "lifecycle.failed":
        return {
          label: "Runtime turn failed",
          detail:
            "The runtime reported failure. Refresh invocation state for the platform outcome.",
          tone: "critical",
        };
      case "lifecycle.cancelled":
        return {
          label: "Runtime turn cancelled",
          detail:
            "The runtime reported cancellation. Platform cancellation may still be reconciling.",
          tone: "warning",
        };
      default:
        return {
          label: "Runtime lifecycle event",
          detail:
            "The runtime reported a lifecycle event. Refresh invocation state for the platform outcome.",
          tone: "neutral",
        };
    }
  }
  switch (event.type) {
    case "lifecycle.accepted":
      return {
        detail: "DataGround accepted the invocation for processing.",
        label: "Invocation accepted",
        tone: "active",
      };
    case "lifecycle.running":
      return {
        detail: "DataGround observed the invocation running.",
        label: "Invocation running",
        tone: "active",
      };
    case "lifecycle.cancellation.requested":
    case "lifecycle.cancellation-requested":
      return {
        detail: "Cancellation was requested. Processing may still be active.",
        label: "Cancellation requested",
        tone: "waiting",
      };
    case "lifecycle.cancelling":
      return {
        detail: "DataGround is reconciling cancellation.",
        label: "Invocation cancelling",
        tone: "waiting",
      };
    case "lifecycle.started":
      return {
        detail: boundedText(event.payload.message, "The runtime started processing."),
        label: "Invocation started",
        tone: "active",
      };
    case "lifecycle.waiting":
      return {
        detail: `Waiting for ${boundedText(event.payload.reason, "an external response")}.`,
        label: "Invocation waiting",
        tone: "waiting",
      };
    case "lifecycle.succeeded":
      return {
        detail: boundedText(event.payload.message, "The invocation completed successfully."),
        label: "Invocation succeeded",
        tone: "success",
      };
    case "lifecycle.failed":
      return {
        detail: `Failure code: ${boundedText(event.payload.code, "not reported")}.`,
        label: "Invocation failed",
        tone: "critical",
      };
    case "lifecycle.cancelled":
      return {
        detail: boundedText(event.payload.reason, "The invocation was cancelled."),
        label: "Invocation cancelled",
        tone: "warning",
      };
    case "output.plan.artifact":
      return {
        detail: planProgress(event.payload),
        label: "Plan updated",
        tone: "neutral",
      };
    case "output.tool.artifact":
      return {
        detail: "The tool output is stored as an artifact.",
        label: "Tool output artifact",
        tone: "neutral",
      };
    case "output.image.artifact":
      return {
        detail: "The generated image is stored as an artifact.",
        label: "Generated image artifact",
        tone: "neutral",
      };
    case "output.patch.artifact":
      return {
        detail: boundedText(event.payload.preview, "The patch is stored as an artifact."),
        label: "File patch artifact",
        tone: "neutral",
      };
    case "activity.file.started":
      return {
        detail: "The runtime started a file change.",
        label: "File change started",
        tone: "active",
      };
    case "activity.file.completed":
      return {
        detail: `Reported changes: ${boundedNumber(event.payload.changeCount) ?? "not reported"}.`,
        label:
          event.payload.status === "denied"
            ? "File change denied"
            : event.payload.status === "failed"
              ? "File change failed"
              : "File change completed",
        tone:
          event.payload.status === "failed" || event.payload.status === "denied"
            ? "critical"
            : "neutral",
      };
    case "output.command.artifact":
      return {
        detail: boundedText(event.payload.preview, "The command output is stored as an artifact."),
        label: "Command output artifact",
        tone: "neutral",
      };
    case "output.message.artifact":
      return {
        detail: boundedText(
          event.payload.preview,
          "The completed message is stored as an artifact.",
        ),
        label:
          event.payload.phase === "commentary"
            ? "Progress message artifact"
            : "Completed answer artifact",
        tone: "neutral",
      };
    case "output.message.completed":
      return {
        detail: boundedText(event.payload.text, "The completed message has no text preview."),
        label:
          event.payload.phase === "commentary"
            ? "Progress message"
            : event.payload.phase === "final"
              ? "Final answer"
              : "Completed message",
        tone: "neutral",
      };
    case "output.text.delta":
      return {
        detail: boundedText(event.payload.text, "Text output was recorded without a preview."),
        label: "Text output",
        tone: "neutral",
      };
    case "activity.tool.started":
      return {
        detail: `Tool: ${boundedText(event.payload.name, "unnamed")}.`,
        label: "Tool started",
        tone: "active",
      };
    case "activity.tool.completed":
      return {
        detail: `Result: ${boundedText(event.payload.status, "completed")}.`,
        label:
          event.payload.status === "failed"
            ? "Tool failed"
            : event.payload.status === "denied"
              ? "Tool denied"
              : "Tool completed",
        tone:
          event.payload.status === "failed" || event.payload.status === "denied"
            ? "critical"
            : "neutral",
      };
    case "activity.process.started":
      return {
        detail: `Process: ${boundedText(event.payload.name, "unnamed")}.`,
        label: "Process started",
        tone: "active",
      };
    case "activity.process.completed": {
      const exitCode = boundedNumber(event.payload.exitCode);
      if (event.payload.status === "denied" || event.payload.status === "failed") {
        return {
          detail: exitCode === undefined ? "No exit code was reported." : `Exit code: ${exitCode}.`,
          label: event.payload.status === "denied" ? "Process denied" : "Process failed",
          tone: "critical",
        };
      }
      return {
        detail: exitCode === undefined ? "The process completed." : `Exit code: ${exitCode}.`,
        label: "Process completed",
        tone: exitCode === undefined || exitCode === "0" ? "success" : "critical",
      };
    }
    case "usage.recorded": {
      const total = boundedNumber(event.payload.totalTokens);
      return {
        detail: total === undefined ? "Usage was recorded." : `Total tokens: ${total}.`,
        label: "Usage recorded",
        tone: "neutral",
      };
    }
    case "interaction.approval.requested":
      return {
        detail: `Action: ${boundedText(event.payload.action, "not reported")}.`,
        label: "Approval requested",
        tone: "waiting",
      };
    case "interaction.approval.resolved":
      return {
        detail: `Decision: ${boundedText(event.payload.decision, "recorded")}.`,
        label: "Approval resolved",
        tone: "active",
      };
    case "interaction.question.requested":
      return {
        detail: boundedText(event.payload.prompt, "A response is required."),
        label: "Question requested",
        tone: "waiting",
      };
    case "interaction.question.answered":
      return {
        detail:
          "An authorized response was recorded. Delivery to the runtime may still be pending.",
        label: "Question answered",
        tone: "active",
      };
    case "interaction.approval.expired":
      return {
        detail: "The approval deadline passed. This request no longer accepts a decision.",
        label: "Approval expired",
        tone: "neutral",
      };
    case "interaction.question.expired":
      return {
        detail: "The response deadline passed. This question no longer accepts an answer.",
        label: "Question expired",
        tone: "neutral",
      };
    case "interaction.approval.closed":
      return {
        detail: "The runtime no longer accepts a decision for this request.",
        label: "Approval closed",
        tone: "neutral",
      };
    case "interaction.question.closed":
      return {
        detail: "The runtime no longer accepts an answer for this question.",
        label: "Question closed",
        tone: "neutral",
      };
    case "interaction.approval.delivery.unknown":
      return {
        detail:
          "The approval delivery outcome could not be confirmed. The decision will not be sent again.",
        label: "Approval delivery unknown",
        tone: "critical",
      };
    case "interaction.question.delivery.unknown":
      return {
        detail:
          "The answer delivery outcome could not be confirmed. The answer will not be sent again.",
        label: "Answer delivery unknown",
        tone: "critical",
      };
    case "artifact.available": {
      const descriptor = isRecord(event.payload.descriptor) ? event.payload.descriptor : undefined;
      return {
        detail: `Artifact: ${boundedText(
          descriptor?.name ?? event.payload.name ?? event.payload.artifactId,
          "metadata available",
        )}.`,
        label: "Artifact available",
        tone: "success",
      };
    }
    case "error.occurred":
      return {
        detail: boundedText(event.payload.message, "The runtime reported a safe error."),
        label: "Runtime error",
        tone: "critical",
      };
    default:
      return {
        detail:
          "This event type is not understood by this Workbench version. Its envelope remains preserved for replay.",
        label: "Unknown event",
        tone: "neutral",
      };
  }
}

export function timelineArtifactReference(
  event: TimelineEvent,
): TimelineArtifactReference | undefined {
  const artifactId = event.payload.artifactId;
  return (event.type === "artifact.available" ||
    event.type === "output.message.artifact" ||
    event.type === "output.command.artifact" ||
    event.type === "output.patch.artifact" ||
    event.type === "output.image.artifact" ||
    event.type === "output.tool.artifact" ||
    event.type === "output.plan.artifact") &&
    typeof artifactId === "string" &&
    artifactIdPattern.test(artifactId)
    ? {
        artifactId,
        invocationId: event.invocationId,
        isolationDomainId: event.isolationDomainId,
      }
    : undefined;
}

export function timelineQuestionReference(
  event: TimelineEvent,
): TimelineQuestionReference | undefined {
  const questionId = event.payload.questionId;
  return event.type === "interaction.question.requested" &&
    typeof questionId === "string" &&
    /^qst_[0-9a-z]{20,32}$/u.test(questionId)
    ? { questionId, invocationId: event.invocationId, isolationDomainId: event.isolationDomainId }
    : undefined;
}

export function timelineApprovalReference(
  event: TimelineEvent,
): TimelineApprovalReference | undefined {
  const approvalId = event.payload.approvalId;
  return event.type === "interaction.approval.requested" &&
    typeof approvalId === "string" &&
    approvalIdPattern.test(approvalId)
    ? {
        approvalId,
        invocationId: event.invocationId,
        isolationDomainId: event.isolationDomainId,
      }
    : undefined;
}

const connectionPresentations: Record<
  TimelineConnectionState,
  { label: string; message: string; tone: StatusTone }
> = {
  current: {
    label: "Replay current",
    message: "All events through the displayed cursor have been loaded.",
    tone: "success",
  },
  degraded: {
    label: "Replay degraded",
    message: "Previously loaded events remain visible, but newer events could not be confirmed.",
    tone: "warning",
  },
  loading: {
    label: "Replaying events",
    message: "Retrieving ordered events after the last confirmed cursor.",
    tone: "active",
  },
};

const emptyTimelineMessages: Record<TimelineConnectionState, string | undefined> = {
  current: "The invocation journal currently contains no events.",
  degraded: undefined,
  loading: "No events have been loaded yet.",
};

export function EventTimeline({
  compact = false,
  onInspectEvent,
  connectionState,
  error,
  events,
  hiddenEventCount = 0,
  hasMore = false,
  isReplaying = false,
  onInspectQuestion,
  onInspectApproval,
  onInspectArtifact,
  onReplay,
  reference,
}: EventTimelineProps) {
  const titleId = useId();
  const connection =
    connectionState === "current" && hasMore
      ? {
          label: "More events available",
          message:
            "More retained events follow this page. Replay the next page to continue from the confirmed cursor.",
          tone: "active" as const,
        }
      : connectionPresentations[connectionState];
  const connectionMessage =
    connectionState === "degraded" && events.length === 0
      ? "Event history is unavailable."
      : connection.message;
  const emptyMessage = emptyTimelineMessages[connectionState];
  const cursor = events.at(-1)?.sequence ?? 0;

  const scopeDetails = (
    <dl className="dg-event-timeline__scope">
      <div>
        <dt>Isolation domain</dt>
        <dd>{reference.isolationDomainId}</dd>
      </div>
      <div>
        <dt>Invocation</dt>
        <dd>{reference.invocationId}</dd>
      </div>
      <div>
        <dt>Confirmed cursor</dt>
        <dd>{cursor}</dd>
      </div>
    </dl>
  );
  return (
    <section
      aria-busy={isReplaying || undefined}
      aria-labelledby={titleId}
      className={compact ? "dg-event-timeline dg-event-timeline--compact" : "dg-event-timeline"}
    >
      <div className="dg-event-timeline__heading">
        <div>
          {!compact && <p className="dg-event-timeline__eyebrow">Invocation journal</p>}
          <h2 id={titleId}>{compact ? "Activity events" : "Event timeline"}</h2>
        </div>
        <StatusBadge tone={connection.tone}>{connection.label}</StatusBadge>
      </div>

      {compact ? (
        <details>
          <summary>Replay details</summary>
          {scopeDetails}
        </details>
      ) : (
        scopeDetails
      )}

      <p aria-live="polite" className="dg-event-timeline__connection">
        {connectionMessage}
      </p>

      {error && (
        <div className="dg-event-timeline__error" role="alert">
          <strong>Event replay not confirmed.</strong> {error.message}
          {error.correlationId && (
            <span>
              {" "}
              Correlation: <code>{error.correlationId}</code>
            </span>
          )}
        </div>
      )}

      {hiddenEventCount > 0 && (
        <p className="dg-event-timeline__notice">
          {hiddenEventCount} earlier {hiddenEventCount === 1 ? "event is" : "events are"} outside
          the bounded display. Replay continues from the confirmed cursor.
        </p>
      )}

      {onReplay && (
        <div className="dg-event-timeline__actions">
          <Button isPending={isReplaying} onPress={onReplay} variant="secondary">
            {isReplaying
              ? "Replaying events…"
              : error?.retryable
                ? "Retry replay"
                : hasMore
                  ? "Replay more events"
                  : "Replay new events"}
          </Button>
        </div>
      )}

      {events.length === 0 ? (
        emptyMessage && <p className="dg-event-timeline__empty">{emptyMessage}</p>
      ) : compact ? (
        <DataTable
          label="Run activity events"
          items={events}
          getRowId={(event) => event.id}
          getRowLabel={(event) => `${event.sequence}: ${presentTimelineEvent(event).label}`}
          isLoading={isReplaying}
          columns={[
            { id: "sequence", title: "Order", render: (event) => event.sequence },
            {
              id: "event",
              title: "Event",
              isRowHeader: true,
              render: (event) => (
                <StatusBadge tone={presentTimelineEvent(event).tone}>
                  {presentTimelineEvent(event).label}
                </StatusBadge>
              ),
            },
            {
              id: "summary",
              title: "Summary",
              render: (event) => presentTimelineEvent(event).detail,
            },
            {
              id: "time",
              title: "Occurred",
              render: (event) => (
                <time dateTime={event.occurredAt}>
                  {new Date(event.occurredAt).toLocaleTimeString()}
                </time>
              ),
            },
            {
              id: "actions",
              title: "Inspect",
              render: (event) => {
                const question = timelineQuestionReference(event);
                const approval = timelineApprovalReference(event);
                const artifact = timelineArtifactReference(event);
                return (
                  <div className="dg-event-timeline__row-actions">
                    {onInspectEvent && (
                      <Button
                        variant="quiet"
                        aria-label={`Inspect event ${event.sequence}`}
                        onPress={() => onInspectEvent(event)}
                      >
                        Details
                      </Button>
                    )}
                    {question && onInspectQuestion && (
                      <Button variant="quiet" onPress={() => onInspectQuestion(question)}>
                        View questions
                      </Button>
                    )}
                    {approval && onInspectApproval && (
                      <Button variant="quiet" onPress={() => onInspectApproval(approval)}>
                        Review approval request
                      </Button>
                    )}
                    {artifact && onInspectArtifact && (
                      <Button variant="quiet" onPress={() => onInspectArtifact(artifact)}>
                        Inspect artifact metadata
                      </Button>
                    )}
                  </div>
                );
              },
            },
          ]}
        />
      ) : (
        <ol className="dg-event-timeline__list">
          {events.map((event) => {
            const presentation = presentTimelineEvent(event);
            const questionReference = timelineQuestionReference(event);
            const approvalReference = timelineApprovalReference(event);
            const artifactReference = timelineArtifactReference(event);
            return (
              <li key={event.id}>
                <article className="dg-event-timeline__event">
                  <div className="dg-event-timeline__event-heading">
                    <StatusBadge tone={presentation.tone}>{presentation.label}</StatusBadge>
                    <span className="dg-event-timeline__sequence">Sequence {event.sequence}</span>
                  </div>
                  <p>{presentation.detail}</p>
                  <dl className="dg-event-timeline__metadata">
                    <div>
                      <dt>Type</dt>
                      <dd>{boundedText(event.type, "Unknown")}</dd>
                    </div>
                    <div>
                      <dt>Occurred</dt>
                      <dd>
                        <time dateTime={event.occurredAt}>{event.occurredAt}</time>
                      </dd>
                    </div>
                    <div>
                      <dt>Actor</dt>
                      <dd>{event.actorId}</dd>
                    </div>
                  </dl>
                  {((questionReference && onInspectQuestion) ||
                    (approvalReference && onInspectApproval) ||
                    (artifactReference && onInspectArtifact)) && (
                    <div className="dg-event-timeline__event-actions">
                      {questionReference && onInspectQuestion && (
                        <Button
                          onPress={() => onInspectQuestion(questionReference)}
                          variant="quiet"
                        >
                          View questions
                        </Button>
                      )}
                      {approvalReference && onInspectApproval && (
                        <Button
                          onPress={() => onInspectApproval(approvalReference)}
                          variant="quiet"
                        >
                          Review approval request
                        </Button>
                      )}
                      {artifactReference && onInspectArtifact && (
                        <Button
                          onPress={() => onInspectArtifact(artifactReference)}
                          variant="quiet"
                        >
                          Inspect artifact metadata
                        </Button>
                      )}
                    </div>
                  )}
                </article>
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}

function planProgress(payload: Record<string, unknown>): string {
  const { stepCount, completedCount, inProgressCount } = payload;
  if (
    typeof stepCount !== "number" ||
    !Number.isInteger(stepCount) ||
    stepCount < 0 ||
    stepCount > 256 ||
    typeof completedCount !== "number" ||
    !Number.isInteger(completedCount) ||
    completedCount < 0 ||
    completedCount > stepCount ||
    typeof inProgressCount !== "number" ||
    !Number.isInteger(inProgressCount) ||
    inProgressCount < 0 ||
    inProgressCount > stepCount - completedCount
  )
    return "The plan is stored as an artifact.";
  if (stepCount === 0) return "The plan has no steps.";
  return `${completedCount} of ${stepCount} steps reported complete; ${inProgressCount} in progress.`;
}
