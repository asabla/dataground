import type { PageProps } from "../types";
import { Badge, Button, Empty, Header, Icon, Link, Notice, Table, Tabs } from "../ui";
import { CatalogTree } from "./catalog-tree";
import { RevenueChart, RevenueTable } from "./revenue";

export function SQL({ route, model, dispatch, inspect, scenario }: PageProps) {
  return (
    <div className="split-layout">
      <CatalogTree />
      <div className="split-content">
        <div className="editor-tabs">
          <Link to="/workspace/revenue-notebook">
            <Icon name="notebook" size={15} /> October revenue analysis
          </Link>
          <span className="active">
            <Icon name="sql" size={15} /> Revenue by region
          </span>
        </div>
        <Header
          eyebrow="SQL / Sales analytics"
          title="Revenue by region"
          actions={
            <>
              <span className="save-state">
                {model.savedQuery ? "Saved in Workspace" : "Draft query"}
              </span>
              <Button onPress={() => dispatch({ type: "query-save" })}>Save query</Button>
              {model.queryStatus === "running" ? (
                <Button onPress={() => dispatch({ type: "query-cancel" })}>Cancel query</Button>
              ) : (
                <Button variant="primary" onPress={() => dispatch({ type: "query-run" })}>
                  Run query
                </Button>
              )}
            </>
          }
        />
        <div className="editor-toolbar">
          <span>
            Catalog <strong>retail</strong>
          </span>
          <span>
            Schema <strong>commerce</strong>
          </span>
          <Badge tone="success">Shared SQL · Ready</Badge>
          <Button variant="quiet" onPress={() => inspect("sql-runtime")}>
            Environment details
          </Button>
        </div>
        <div className="sql-editor">
          <div className="line-numbers" aria-hidden="true">
            {Array.from({ length: model.query.split("\n").length }, (_, i) => i + 1).map((line) => (
              <span key={line}>{line}</span>
            ))}
          </div>
          <textarea
            aria-label="SQL query"
            spellCheck={false}
            value={model.query}
            onChange={(event) => dispatch({ type: "query-edit", value: event.target.value })}
          />
        </div>
        <div className="editor-status">
          <span>SQL</span>
          <span>Fictional dataset · Sample execution only</span>
        </div>
        <Tabs base="/sql/revenue" value={route.tab} items={["Results", "Chart", "History"]} />
        <div className="result-area">
          {model.queryStatus === "running" ? (
            <Notice title="Running sample query…">
              The query can be cancelled while it is running.
            </Notice>
          ) : model.queryStatus === "unsupported" ? (
            <Notice title="The prototype does not execute arbitrary SQL" tone="warning">
              Your edits are retained. Restore the example to continue the connected journey.{" "}
              <Button onPress={() => dispatch({ type: "query-reset" })}>
                Restore example query
              </Button>
            </Notice>
          ) : scenario === "failed" ? (
            <Notice title="Query failed" tone="critical">
              The selected environment is unavailable. Your query has been retained.{" "}
              <Button onPress={() => inspect("runtime")}>Inspect environment</Button>
            </Notice>
          ) : route.tab === "history" ? (
            <Table
              label="Query history"
              headers={["Query", "State", "Rows", "Duration", "Source"]}
              rows={
                model.queryRuns
                  ? [
                      {
                        key: "latest",
                        cells: [
                          "Revenue by region",
                          <Badge key="state" tone="success">
                            Succeeded
                          </Badge>,
                          "4",
                          "0.8 s",
                          `${model.queryRuns} sample execution${model.queryRuns === 1 ? "" : "s"}`,
                        ],
                      },
                    ]
                  : []
              }
              empty="Run the example query to see its execution history."
            />
          ) : model.queryStatus === "complete" ? (
            <>
              <div className="section-title">
                <h2>{route.tab === "chart" ? "Revenue comparison" : "Query results"}</h2>
                <span className="muted">4 rows · 0.8 s · Simulated</span>
              </div>
              {route.tab === "chart" ? <RevenueChart /> : <RevenueTable />}
              <div className="result-links">
                <Link to="/workspace">View saved work</Link>
                <Link to="/catalog/orders">Inspect source table</Link>
              </div>
            </>
          ) : (
            <Empty
              title={model.queryStatus === "cancelled" ? "Query cancelled" : "Ready to explore"}
            >
              Run the example query to compare October revenue across regions.
            </Empty>
          )}
        </div>
      </div>
    </div>
  );
}
