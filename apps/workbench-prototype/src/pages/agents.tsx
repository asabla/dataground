import type { PageProps } from "../types";
import {
  Badge,
  Button,
  Details,
  Field,
  Filter,
  Header,
  Icon,
  Link,
  Notice,
  Table,
  Tabs,
} from "../ui";
import { ResourceName } from "./resources";
import { runLabel } from "./run-status";
import { RunTable } from "./run-table";

export function Agents({ route, model, dispatch, inspect, query, setQuery }: PageProps) {
  if (route.id === "operations-assistant")
    return (
      <>
        <Header
          eyebrow={<Link to="/agents">Agents / Persistent assistants</Link>}
          title="Operations assistant"
          description="A persistent assistant with its own memory, schedules, skills, and channels."
        />
        <Tabs
          base="/agents/operations-assistant"
          value={route.tab}
          items={["Overview", "Memory", "Skills", "Schedules", "Channels"]}
        />
        <div className="content-pad">
          <Badge tone="success">Available · Fictional profile</Badge>
          <h2>
            {route.tab === "overview"
              ? "Assistant profile"
              : route.tab[0]?.toUpperCase() + route.tab.slice(1)}
          </h2>
          <Table
            label="Assistant configuration"
            headers={["Item", "State", "Details"]}
            rows={
              route.tab === "memory"
                ? [
                    {
                      key: "m",
                      cells: [
                        "Operations preferences",
                        "Retained",
                        "Weekly report uses the retail calendar",
                      ],
                    },
                  ]
                : route.tab === "skills"
                  ? [
                      {
                        key: "s",
                        cells: ["Revenue reporting", "Version 2", "Reviewed skill template"],
                      },
                    ]
                  : route.tab === "schedules"
                    ? [
                        {
                          key: "s",
                          cells: [
                            "Weekly operations summary",
                            "Paused",
                            "Mondays, 08:00 · Europe/Stockholm",
                          ],
                        },
                      ]
                    : route.tab === "channels"
                      ? [
                          {
                            key: "c",
                            cells: ["Workbench", "Enabled", "Interactive questions and approvals"],
                          },
                          {
                            key: "e",
                            cells: [
                              "External messaging",
                              "Not configured",
                              "Requires a separately authorized channel",
                            ],
                          },
                        ]
                      : [
                          {
                            key: "p",
                            cells: [
                              "Profile",
                              "Persistent",
                              "Memory and schedule state outlive individual runs",
                            ],
                          },
                          {
                            key: "a",
                            cells: [
                              "Authority",
                              "Scoped",
                              "Decisions remain subject to current policy",
                            ],
                          },
                        ]
            }
          />
        </div>
      </>
    );
  if (!route.id)
    return (
      <>
        <Header
          eyebrow="Build and operate"
          title="Agents"
          description="Reusable services and persistent assistants with clear execution boundaries."
          actions={
            <Button variant="primary" onPress={() => inspect("new-agent")}>
              <Icon name="plus" /> New agent service
            </Button>
          }
        />
        <Tabs base="/agents" value={route.tab} items={["Services", "Persistent assistants"]} />
        <div className="content-pad">
          <Filter value={query} onChange={setQuery} placeholder="Search agents" />
          {route.tab === "persistent-assistants" ? (
            <Table
              label="Persistent assistants"
              headers={["Name", "State", "Schedule", "Channels"]}
              rows={
                "operations assistant".includes(query.toLowerCase())
                  ? [
                      {
                        key: "assistant",
                        cells: [
                          <ResourceName
                            key="n"
                            name="Operations assistant"
                            kind="Agent service"
                            to="/agents/operations-assistant"
                          />,
                          <Badge key="s" tone="success">
                            Available
                          </Badge>,
                          "1 paused schedule",
                          "Workbench",
                        ],
                      },
                    ]
                  : []
              }
            />
          ) : (
            <Table
              label="Agent services"
              headers={["Name", "Published version", "Route", "Last run", "Updated"]}
              rows={
                model.agentName.toLowerCase().includes(query.toLowerCase())
                  ? [
                      {
                        key: "revenue",
                        cells: [
                          <ResourceName
                            key="n"
                            name={model.agentName}
                            kind="Agent service"
                            to="/agents/revenue"
                          />,
                          model.publication === "published"
                            ? "Version 2"
                            : model.publication === "uncertain"
                              ? "Unknown"
                              : "Version 1 retired · Version 2 draft",
                          model.routeAssigned ? "stable → Version 2" : "Version 2 not assigned",
                          model.runStarted ? (
                            <Link key="r" to="/runs/agent-review">
                              {runLabel(model)}
                            </Link>
                          ) : (
                            "Not run"
                          ),
                          "Today, 09:30",
                        ],
                      },
                    ]
                  : []
              }
            />
          )}
        </div>
      </>
    );
  return (
    <>
      <Header
        eyebrow={<Link to="/agents">Agents / Services</Link>}
        title={model.agentName}
        description="Create a governed revenue summary from the commerce dataset."
        actions={
          <>
            <Badge tone={model.publication === "published" ? "success" : "warning"}>
              {model.publication === "published"
                ? "Published"
                : model.publication === "uncertain"
                  ? "Outcome unknown"
                  : "Draft"}
            </Badge>
            <Button
              variant="primary"
              isDisabled={!model.routeAssigned}
              onPress={() => inspect("invoke")}
            >
              Run agent
            </Button>
          </>
        }
      />
      <Tabs
        base="/agents/revenue"
        value={route.tab}
        items={["Overview", "Build", "Versions", "Deployments", "Runs"]}
      />
      <div className="content-pad">
        {model.publication === "uncertain" && (
          <Notice title="Publication outcome is unknown" tone="warning">
            The exact request is retained. Do not submit a different version.{" "}
            <Button onPress={() => dispatch({ type: "publication-observe" })}>
              Check publication state
            </Button>
          </Notice>
        )}
        {route.tab === "build" ? (
          <div className="form-layout">
            <section>
              <h2>Service definition</h2>
              <Field
                label="Service name"
                value={model.agentName}
                disabled={model.publication !== "draft"}
                onChange={(name) => dispatch({ type: "agent-edit", name, purpose: model.purpose })}
              />
              <Field
                label="Instructions"
                value={model.purpose}
                multiline
                disabled={model.publication !== "draft"}
                onChange={(purpose) =>
                  dispatch({ type: "agent-edit", name: model.agentName, purpose })
                }
              />
              <div className="field">
                <span>Interaction input</span>
                <div className="input-preview">
                  <strong>Analysis request</strong>
                  <p>One required text prompt. Ask for the report you need.</p>
                  <code>prompt: string</code>
                </div>
              </div>
              <div className="actions">
                <Link to="/agents/revenue?tab=versions">
                  Review version <Icon name="arrow" size={15} />
                </Link>
              </div>
            </section>
            <aside className="detail-aside">
              <h3>Runtime & access</h3>
              <Details
                values={[
                  ["Runtime profile", "Governed analyst"],
                  ["Data access", "retail.commerce · read"],
                  ["Output destination", "Workspace artifacts"],
                  ["Publication", "Approval required"],
                ]}
              />
              <p className="muted">
                The sample profile illustrates a reviewed capability set. It does not grant access
                to a live runtime.
              </p>
            </aside>
          </div>
        ) : route.tab === "versions" ? (
          <>
            <div className="section-title">
              <h2>Version history</h2>
              <Button
                variant="primary"
                isDisabled={model.publication !== "draft"}
                onPress={() => inspect("publish")}
              >
                Review publication
              </Button>
            </div>
            <Table
              label="Agent versions"
              headers={["Version", "State", "Created by", "Input", "Output"]}
              rows={[
                {
                  key: "v2",
                  cells: [
                    "Version 2",
                    <Badge key="s" tone={model.publication === "published" ? "success" : "warning"}>
                      {model.publication}
                    </Badge>,
                    "Alex Morgan",
                    "Analysis request",
                    "Summary and regional revenue",
                  ],
                },
                {
                  key: "v1",
                  cells: [
                    "Version 1",
                    <Badge key="retired">Retired</Badge>,
                    "Alex Morgan",
                    "Analysis request",
                    <Link key="history" to="/runs/previous-summary">
                      Inspect previous output
                    </Link>,
                  ],
                },
              ]}
            />
            <div className="review-contract">
              <h3>What this version does</h3>
              <p>{model.purpose}</p>
              <details>
                <summary>Inspect input and output contracts</summary>
                <pre>
                  {JSON.stringify(
                    {
                      input: { prompt: "required string" },
                      output: { summary: "text", regionalRevenue: "artifact reference" },
                    },
                    null,
                    2,
                  )}
                </pre>
              </details>
            </div>
            {model.publication === "published" && (
              <Link className="primary-link" to="/agents/revenue?tab=deployments">
                Assign a deployment route <Icon name="arrow" />
              </Link>
            )}
          </>
        ) : route.tab === "deployments" ? (
          <>
            <div className="section-title">
              <h2>Deployment routes</h2>
              <Button
                variant="primary"
                isDisabled={model.publication !== "published"}
                onPress={() => inspect("route")}
              >
                {model.routeAssigned ? "Review route" : "Assign route"}
              </Button>
            </div>
            {model.publication !== "published" && (
              <Notice title="Publish a version first">
                A route can only select a published version.{" "}
                <Link to="/agents/revenue?tab=versions">Review version 2</Link>.
              </Notice>
            )}
            <Table
              label="Deployment routes"
              headers={["Route", "Version", "Observed state", "Updated"]}
              rows={
                model.routeAssigned
                  ? [
                      {
                        key: "stable",
                        cells: [
                          "stable",
                          "Version 2",
                          <Badge key="s" tone="success">
                            Assigned
                          </Badge>,
                          "Just now",
                        ],
                      },
                    ]
                  : []
              }
              empty="No route is assigned. Publication and routing are separate actions."
            />
          </>
        ) : route.tab === "runs" ? (
          <RunTable model={model} onlyAgent />
        ) : (
          <div className="detail-columns">
            <section>
              <h2>Ready for the next step</h2>
              <ol className="setup-list">
                <li>
                  <span className="step-marker">1</span>
                  <div>
                    <strong>Define the service</strong>
                    <p>Review instructions, input, and runtime access.</p>
                    <Link to="/agents/revenue?tab=build">Open build settings</Link>
                  </div>
                </li>
                <li>
                  <span className="step-marker">2</span>
                  <div>
                    <strong>
                      {model.publication === "published"
                        ? "Version 2 is published"
                        : "Review and publish version 2"}
                    </strong>
                    <p>Publication freezes this service definition.</p>
                    <Link to="/agents/revenue?tab=versions">Review versions</Link>
                  </div>
                </li>
                <li>
                  <span className="step-marker">3</span>
                  <div>
                    <strong>
                      {model.routeAssigned
                        ? "stable selects version 2"
                        : "Choose the version new runs use"}
                    </strong>
                    <p>A route selects a published version for new work.</p>
                    <Link to="/agents/revenue?tab=deployments">Manage deployment routes</Link>
                  </div>
                </li>
              </ol>
            </section>
            <aside className="detail-aside">
              <h3>Service context</h3>
              <Details
                values={[
                  ["Workspace", "Retail operations"],
                  ["Created by", "Alex Morgan"],
                  ["Current version", "Version 2"],
                  ["Route", model.routeAssigned ? "stable" : "Version 2 not assigned"],
                ]}
              />
              <Button variant="quiet" onPress={() => inspect("metadata")}>
                Technical details
              </Button>
            </aside>
          </div>
        )}
      </div>
    </>
  );
}
