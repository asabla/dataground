import { useState } from "react";
import type { PageProps } from "../types";
import { Badge, Details, Filter, Header, Icon, Link, Table, Tabs } from "../ui";
import { ResourceName } from "./resources";
import { RunTable } from "./run-table";
import { TaskGraph } from "./task-graph";

export function Jobs({ route, model, inspect, query, setQuery }: PageProps) {
  const [filter, setFilter] = useState("all");
  if (route.id)
    return (
      <>
        <Header
          eyebrow={<Link to="/jobs">Jobs & Runs / Jobs</Link>}
          title="Daily revenue refresh"
          description="Prepare and publish the daily commerce revenue table."
          actions={
            <Link className="primary-link" to="/runs/daily-refresh">
              Inspect latest run <Icon name="arrow" />
            </Link>
          }
        />
        <Tabs
          base="/jobs/revenue-refresh"
          value={route.tab}
          items={["Overview", "Runs", "Tasks", "Configuration"]}
        />
        <div className="content-pad">
          {route.tab === "runs" ? (
            <RunTable model={model} />
          ) : route.tab === "configuration" ? (
            <Details
              values={[
                ["Schedule", "Daily at 09:00 · Europe/Stockholm"],
                ["Execution identity", "Revenue refresh service"],
                ["Source", "Commerce orders"],
                ["Target", "retail.commerce.orders"],
                ["Failure notification", "Workspace attention list"],
              ]}
            />
          ) : (
            <>
              <div className="section-title">
                <h2>{route.tab === "tasks" ? "Task dependencies" : "Latest execution"}</h2>
                <Badge tone={model.jobRepaired ? "success" : "critical"}>
                  {model.jobRepaired ? "Succeeded after repair" : "Failed at Validate totals"}
                </Badge>
              </div>
              <TaskGraph repaired={model.jobRepaired} inspect={inspect} />
              <Link to="/runs/daily-refresh">Open run details and recovery</Link>
              <div className="related">
                <h3>Published dataset</h3>
                <Link to="/catalog/orders">retail.commerce.orders</Link>
              </div>
            </>
          )}
        </div>
      </>
    );
  return (
    <>
      <Header
        eyebrow="Operate"
        title="Jobs & Runs"
        description="Manage scheduled work and inspect executions across the workspace."
      />
      <Tabs base="/jobs" value={route.tab} items={["Jobs", "Runs"]} />
      <div className="content-pad">
        {route.tab === "runs" ? (
          <>
            <div className="filterbar">
              <label className="select-label">
                Run state
                <select value={filter} onChange={(e) => setFilter(e.target.value)}>
                  <option value="all">All states</option>
                  <option value="failed">Failed</option>
                  <option value="waiting">Waiting for input</option>
                  <option value="succeeded">Succeeded</option>
                </select>
              </label>
              <span className="muted">Workspace sample · Latest executions</span>
            </div>
            <RunTable model={model} filter={filter} />
          </>
        ) : (
          <>
            <Filter value={query} onChange={setQuery} placeholder="Search jobs" />
            <Table
              label="Jobs"
              headers={["Name", "Schedule", "Latest run", "Next run", "Created by"]}
              rows={
                "daily revenue refresh".includes(query.toLowerCase())
                  ? [
                      {
                        key: "daily",
                        cells: [
                          <ResourceName
                            key="n"
                            name="Daily revenue refresh"
                            kind="Job"
                            to="/jobs/revenue-refresh"
                          />,
                          "Daily · 09:00",
                          <Link key="r" to="/runs/daily-refresh">
                            <Badge tone={model.jobRepaired ? "success" : "critical"}>
                              {model.jobRepaired ? "Succeeded" : "Failed"}
                            </Badge>
                          </Link>,
                          "Tomorrow, 09:00",
                          "Retail data team",
                        ],
                      },
                    ]
                  : []
              }
            />
          </>
        )}
      </div>
    </>
  );
}
