import { useState } from "react";
import { money } from "../data";
import type { PageProps } from "../types";
import {
  Badge,
  Button,
  Details,
  Empty,
  Filter,
  Header,
  Icon,
  Link,
  Notice,
  Table,
  Tabs,
} from "../ui";
import { ResourceName } from "./resources";
import { RevenueChart, RevenueTable } from "./revenue";

export function Artifacts({ route, model, query, setQuery, inspect }: PageProps) {
  const [revealed, setRevealed] = useState(false);
  const origin =
    route.id === "agent-summary"
      ? "agent-review"
      : route.id === "job-summary"
        ? "daily-refresh"
        : "previous-summary";
  const runNumber = origin === "agent-review" ? "43" : origin === "daily-refresh" ? "184" : "42";
  const originName = origin === "daily-refresh" ? "Daily revenue refresh" : model.agentName;
  if (
    (origin === "agent-review" && model.run !== "succeeded") ||
    (origin === "daily-refresh" && !model.jobRepaired)
  )
    return (
      <>
        <Header title="Output not retained" />
        <Empty title="No completed output">
          Return to the <Link to={`/runs/${origin}`}>originating run</Link> to inspect its state.
        </Empty>
      </>
    );
  if (route.id)
    return (
      <>
        <Header
          eyebrow={<Link to="/artifacts">Artifacts</Link>}
          title={origin === "daily-refresh" ? "Daily revenue summary" : "October revenue summary"}
          description="A retained report with its source and execution context."
          actions={<Badge tone="success">Retained</Badge>}
        />
        <Tabs
          base={`/artifacts/${route.id}`}
          value={route.tab}
          items={["Preview", "Provenance", "Retention"]}
        />
        <div className="detail-columns">
          <section>
            {route.tab === "provenance" ? (
              <>
                <h2>Where this output came from</h2>
                <div className="lineage">
                  <Link to="/catalog/orders">orders</Link>
                  <Icon name="arrow" />
                  <Link to={`/runs/${origin}`}>
                    {originName} / Run {runNumber}
                  </Link>
                  <Icon name="arrow" />
                  <strong>Summary</strong>
                </div>
                <Details
                  values={[
                    [
                      "Source dataset",
                      <Link key="s" to="/catalog/orders">
                        retail.commerce.orders
                      </Link>,
                    ],
                    [
                      "Producing run",
                      <Link key="r" to={`/runs/${origin}`}>
                        {originName} · Run {runNumber}
                      </Link>,
                    ],
                    [
                      "Source definition",
                      <Link
                        key="v"
                        to={
                          origin === "daily-refresh"
                            ? "/jobs/revenue-refresh"
                            : "/agents/revenue?tab=versions"
                        }
                      >
                        {origin === "daily-refresh"
                          ? "Daily revenue refresh"
                          : `${model.agentName} · Version ${origin === "agent-review" && model.runStarted ? "2" : "1"}`}
                      </Link>,
                    ],
                  ]}
                />
              </>
            ) : route.tab === "retention" ? (
              <>
                <h2>Retention</h2>
                <Notice title="Retained in workspace storage" tone="success">
                  The sample receipt confirms retention. This state is independent of the run's
                  success label.
                </Notice>
                <Details
                  values={[
                    ["Retention policy", "Reports · 90 days"],
                    [
                      "Retained at",
                      origin === "previous-summary" ? "28 Oct 2026, 16:30" : "Just now (sample)",
                    ],
                    ["Deletion", "Not requested"],
                  ]}
                />
              </>
            ) : (
              <>
                <div className="section-title">
                  <h2>Report preview</h2>
                  <Button onPress={() => setRevealed((value) => !value)}>
                    {revealed ? "Hide content" : "Read content"}
                  </Button>
                </div>
                {revealed ? (
                  <article className="report">
                    <p className="eyebrow">Northstar Retail / Sample report</p>
                    <h2>Revenue by region</h2>
                    <p>
                      Europe led regional net revenue at {money(284350)}. North America contributed{" "}
                      {money(246800)}. Values are fictional and provided for design review.
                    </p>
                    <RevenueChart />
                    <RevenueTable />
                  </article>
                ) : (
                  <Notice title="Restricted content">
                    The metadata is available. Read the content explicitly to inspect the sample
                    report.
                  </Notice>
                )}
              </>
            )}
          </section>
          <aside className="detail-aside">
            <h3>Artifact details</h3>
            <Details
              values={[
                ["Type", "Markdown report"],
                ["Size", "4.2 KB"],
                ["Sensitivity", "Restricted"],
                [
                  "Producing run",
                  <Link key="r" to={`/runs/${origin}`}>
                    Run {runNumber} · {originName}
                  </Link>,
                ],
                [
                  "Source",
                  <Link key="s" to="/catalog/orders">
                    orders
                  </Link>,
                ],
              ]}
            />
            <Button variant="quiet" onPress={() => inspect("metadata")}>
              Integrity and identifiers
            </Button>
          </aside>
        </div>
      </>
    );
  return (
    <>
      <Header
        eyebrow="Results and evidence"
        title="Artifacts"
        description="Find retained outputs and follow them back to their source."
      />
      <div className="content-pad">
        <Filter value={query} onChange={setQuery} placeholder="Search artifacts" />
        <Table
          label="Artifacts"
          headers={["Name", "Type", "Producing run", "Retention", "Created"]}
          rows={[
            {
              id: "revenue-summary",
              run: "previous-summary",
              name: "October revenue summary",
              source: "Revenue analyst / Run 42",
              created: "Yesterday, 16:30",
            },
            ...(model.run === "succeeded"
              ? [
                  {
                    id: "agent-summary",
                    run: "agent-review",
                    name: "October revenue summary · latest agent run",
                    source: `${model.agentName} / Run 43`,
                    created: "Just now",
                  },
                ]
              : []),
            ...(model.jobRepaired
              ? [
                  {
                    id: "job-summary",
                    run: "daily-refresh",
                    name: "Daily revenue summary · repaired run",
                    source: "Daily revenue refresh / Run 184",
                    created: "Just now",
                  },
                ]
              : []),
          ]
            .filter((item) => item.name.toLowerCase().includes(query.toLowerCase()))
            .map((item) => ({
              key: item.id,
              cells: [
                <ResourceName
                  key="name"
                  name={item.name}
                  kind="Artifact"
                  to={`/artifacts/${item.id}`}
                />,
                "Markdown report",
                <Link key="origin" to={`/runs/${item.run}`}>
                  {item.source}
                </Link>,
                <Badge key="retention" tone="success">
                  Retained
                </Badge>,
                item.created,
              ],
            }))}
        />
      </div>
    </>
  );
}
