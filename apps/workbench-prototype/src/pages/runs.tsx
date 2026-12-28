import { useState } from "react";
import type { PageProps } from "../types";
import { Badge, Button, Details, Empty, Header, Icon, Link, Notice, Table, Tabs } from "../ui";
import { RevenueTable } from "./revenue";
import { runLabel, runTone } from "./run-status";
import { TaskGraph } from "./task-graph";

export function Runs({ route, model, dispatch, inspect, scenario }: PageProps) {
  const [answer, setAnswer] = useState("");
  const [showResult, setShowResult] = useState(false);
  const job = route.id === "daily-refresh";
  const historical = route.id === "previous-summary";
  const complete = job ? model.jobRepaired : historical || model.run === "succeeded";
  const title = job
    ? "Daily revenue refresh"
    : historical
      ? "October revenue summary (previous run)"
      : "October revenue summary";
  const artifact = historical ? "revenue-summary" : job ? "job-summary" : "agent-summary";
  const tab = route.tab;
  const waiting = !job && !historical && ["question", "approval"].includes(model.run);
  const activity = [
    "Run accepted",
    "Read commerce schema",
    "Calculate regional revenue",
    ...(historical
      ? ["Summary retained"]
      : model.run === "question"
        ? ["Waiting for region selection"]
        : model.answer
          ? [`Answer recorded: ${model.answer}`]
          : []),
    ...(!historical && model.run === "succeeded"
      ? ["Publication approved", "Summary retained"]
      : !historical && model.run === "approval"
        ? ["Waiting for publication approval"]
        : []),
  ];
  return (
    <>
      <Header
        eyebrow={
          <>
            <Link to={job ? "/jobs/revenue-refresh" : "/agents/revenue?tab=runs"}>
              {job ? "Jobs / Daily revenue refresh" : `Agents / ${model.agentName}`}
            </Link>
            <span>/</span>Run {job ? "184" : historical ? "42" : "43"}
          </>
        }
        title={title}
        description={
          job
            ? "Started today at 09:00 by schedule"
            : historical
              ? "Completed yesterday at 16:30"
              : `Started by Alex Morgan · Version ${model.runStarted ? "2" : "1"} · stable`
        }
        actions={
          <>
            <Badge tone={complete ? "success" : job ? "critical" : runTone(model)}>
              {complete ? "Succeeded" : job ? "Failed" : runLabel(model)}
            </Badge>
            {waiting && <Button onPress={() => inspect("cancel")}>Cancel run</Button>}
            <Button variant="quiet" onPress={() => inspect("metadata")}>
              Details
            </Button>
          </>
        }
      />
      {!job && !historical && model.run === "question" && (
        <div className="decision-band">
          <div>
            <Badge tone="warning">Answer needed</Badge>
            <h2>Which regions should the summary cover?</h2>
            <p>The agent is waiting. No publication action has been taken.</p>
          </div>
          <div className="decision-controls">
            <label>
              Regions
              <select
                aria-label="Regions to analyze"
                value={answer}
                onChange={(event) => setAnswer(event.target.value)}
                disabled={scenario === "expired"}
              >
                <option value="">Choose regions</option>
                <option>All regions</option>
              </select>
            </label>
            <Button
              variant="primary"
              isDisabled={!answer || scenario === "expired"}
              onPress={() =>
                dispatch({ type: "answer", value: answer, expired: scenario === "expired" })
              }
            >
              Submit answer
            </Button>
          </div>
          {scenario === "expired" && (
            <Notice title="The answer deadline has passed" tone="warning">
              The request remains visible, but cannot accept an answer.
            </Notice>
          )}
        </div>
      )}
      {!job && !historical && model.run === "approval" && (
        <div className="decision-band">
          <div>
            <Badge tone="warning">Approval needed</Badge>
            <h2>Publish the revenue summary to workspace artifacts?</h2>
            <p>
              Requested scope: {model.answer}. Review the destination and effect before deciding.
            </p>
          </div>
          <Button variant="primary" onPress={() => inspect("approval")}>
            Review approval
          </Button>
        </div>
      )}
      {!job && !historical && model.run === "cancelling" && (
        <div className="content-pad">
          <Notice title="Cancellation requested" tone="warning">
            Execution has not yet been confirmed stopped.{" "}
            <Button onPress={() => dispatch({ type: "cancel-complete" })}>
              Observe stopped sample
            </Button>
          </Notice>
        </div>
      )}
      <Tabs
        base={`/runs/${route.id}`}
        value={tab}
        items={["Overview", "Activity", "Results", "Files", "Audit"]}
      />
      <div className="content-pad">
        {tab === "activity" ? (
          job ? (
            <Table
              label="Task activity"
              headers={["Task", "State", "Duration", "Details"]}
              rows={[
                ["Read orders", "Succeeded", "18 s"],
                ["Validate totals", model.jobRepaired ? "Succeeded" : "Failed", "4 s"],
                [
                  "Publish summary",
                  model.jobRepaired ? "Succeeded" : "Not run",
                  model.jobRepaired ? "25 s" : "—",
                ],
              ].map((row) => ({
                key: row[0] as string,
                cells: [
                  ...row,
                  row[0] === "Validate totals" ? (
                    <Button key="detail" variant="quiet" onPress={() => inspect("task")}>
                      Inspect task
                    </Button>
                  ) : (
                    "—"
                  ),
                ],
              }))}
            />
          ) : (
            <div className="activity-list">
              {activity.map((value, i) => (
                <div key={value}>
                  <span className="activity-index">{i + 1}</span>
                  <div>
                    <strong>{value}</strong>
                    <p>
                      {i === 0
                        ? "Platform lifecycle"
                        : i === 1
                          ? "Tool · Catalog read"
                          : i === 2
                            ? "Tool · SQL analysis"
                            : "Interaction event"}
                    </p>
                  </div>
                  <Button variant="quiet" onPress={() => inspect(i === 1 ? "catalog" : "metadata")}>
                    Inspect
                  </Button>
                </div>
              ))}
            </div>
          )
        ) : tab === "results" ? (
          complete ? (
            <>
              <div className="section-title">
                <h2>Regional revenue summary</h2>
                <Button onPress={() => setShowResult((value) => !value)}>
                  {showResult ? "Hide result" : "Show result"}
                </Button>
              </div>
              {showResult ? (
                <>
                  <p>
                    Europe contributed the largest share of revenue in this fictional dataset.
                    Review the breakdown and retained artifact for provenance.
                  </p>
                  <RevenueTable />
                </>
              ) : (
                <Notice title="Result content is not loaded">
                  Reveal the sample result explicitly. Production reads require current resource
                  access.
                </Notice>
              )}
              <div className="result-links">
                <Link to={`/artifacts/${artifact}`}>Open retained summary</Link>
                <Link to="/catalog/orders">Inspect source table</Link>
              </div>
            </>
          ) : (
            <Empty title="No completed result">
              {job
                ? "Resolve the failed task before a result can be published."
                : "This run has not completed successfully. Required decisions appear above."}
            </Empty>
          )
        ) : tab === "files" ? (
          <Table
            label="Run artifacts"
            headers={["Name", "Type", "Retention", "Access"]}
            rows={
              complete
                ? [
                    {
                      key: "summary",
                      cells: [
                        <Link key="name" to={`/artifacts/${artifact}`}>
                          Revenue summary
                        </Link>,
                        "Markdown report",
                        "Retained",
                        "Restricted content",
                      ],
                    },
                  ]
                : []
            }
            empty="This run has not retained an output yet."
          />
        ) : tab === "audit" ? (
          <Table
            label="Run audit"
            headers={["Event", "Actor", "Decision", "Resource"]}
            rows={[
              {
                key: "entry",
                cells: [
                  "Run requested",
                  job ? "Scheduler" : "Alex Morgan",
                  "Allowed",
                  job ? "Daily revenue refresh" : model.agentName,
                ],
              },
              {
                key: "read",
                cells: ["Source read", "Governed workload", "Allowed", "retail.commerce.orders"],
              },
            ]}
          />
        ) : (
          <>
            <div className="section-title">
              <h2>{job ? "Execution path" : "Run summary"}</h2>
              <Link to={`/runs/${route.id}?tab=activity`}>
                View activity <Icon name="arrow" size={15} />
              </Link>
            </div>
            {job ? (
              <>
                <TaskGraph repaired={model.jobRepaired} inspect={inspect} />
                {!model.jobRepaired && (
                  <Notice title="Validate totals failed" tone="critical">
                    The source partition is missing the currency column. Downstream publication did
                    not run.{" "}
                    <Button onPress={() => inspect("task")}>Inspect failure and recovery</Button>
                  </Notice>
                )}
              </>
            ) : (
              <div className="run-overview">
                <div>
                  <h3>
                    {complete
                      ? "The summary is ready"
                      : model.run === "denied"
                        ? "Publication was denied"
                        : model.run === "cancelled"
                          ? "The run was cancelled"
                          : model.run === "cancelling"
                            ? "Cancellation is in progress"
                            : "Analysis is waiting for a decision"}
                  </h3>
                  <p>
                    {complete
                      ? "The result and its source references have been retained. Open the result to inspect the regional breakdown."
                      : "The execution context remains available while you review the current state."}
                  </p>
                  {complete && (
                    <Link className="primary-link" to={`/runs/${route.id}?tab=results`}>
                      Inspect result <Icon name="arrow" />
                    </Link>
                  )}
                </div>
                <Details
                  values={[
                    [
                      "Service",
                      <Link key="service" to="/agents/revenue">
                        {model.agentName}
                      </Link>,
                    ],
                    ["Version", historical || !model.runStarted ? "Version 1" : "Version 2"],
                    [
                      "Source",
                      <Link key="source" to="/catalog/orders">
                        retail.commerce.orders
                      </Link>,
                    ],
                    ["Output", complete ? "Revenue summary · retained" : "Not yet retained"],
                  ]}
                />
              </div>
            )}
          </>
        )}
      </div>
    </>
  );
}
