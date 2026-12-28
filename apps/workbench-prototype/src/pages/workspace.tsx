import { notebookCode } from "../data";
import type { PageProps } from "../types";
import { Badge, Button, Filter, Header, Icon, Link, Notice } from "../ui";
import { ResourceTable } from "./resources";
import { RevenueChart, RevenueTable } from "./revenue";

export function Workspace({
  route,
  model,
  dispatch,
  inspect,
  query,
  setQuery,
  scenario,
}: PageProps) {
  if (!route.id)
    return (
      <>
        <Header
          eyebrow="Build and analyze"
          title="Workspace"
          description="Your notebooks, queries, and files in one place."
          actions={
            <Link className="primary-link" to="/workspace/revenue-notebook">
              <Icon name="plus" /> Open notebook
            </Link>
          }
        />
        <div className="content-pad">
          <div className="folder-strip">
            <Icon name="workspace" />
            <strong>Sales analytics</strong>
            <span className="muted">Shared workspace folder</span>
          </div>
          <Filter value={query} onChange={setQuery} placeholder="Search workspace files" />
          <ResourceTable workspace saved={model.savedQuery} query={query} />
        </div>
      </>
    );
  return (
    <div className="split-layout">
      <aside className="resource-tree" aria-label="Workspace files">
        <div className="tree-heading">
          <Link to="/workspace">
            <Icon name="workspace" /> Workspace
          </Link>
        </div>
        <details open>
          <summary>Sales analytics</summary>
          <Link className="selected" to="/workspace/revenue-notebook">
            <Icon name="notebook" size={15} /> October revenue analysis
          </Link>
          <Link to="/sql/revenue">
            <Icon name="sql" size={15} /> Revenue by region
          </Link>
        </details>
        <Button variant="quiet" onPress={() => inspect("catalog")}>
          <Icon name="catalog" /> Browse data
        </Button>
        <div className="tree-footer">
          Files and execution are separate.
          <br />
          Save the document to retain edits.
        </div>
      </aside>
      <div className="split-content">
        <div className="editor-tabs">
          <span className="active">
            <Icon name="notebook" size={15} /> October revenue analysis
          </span>
          <Link to="/sql/revenue">
            <Icon name="sql" size={15} /> Revenue by region
          </Link>
        </div>
        <Header
          eyebrow={<Link to="/workspace">Workspace / Sales analytics</Link>}
          title="October revenue analysis"
          actions={
            <>
              <span className="save-state">
                {model.notebookSaved ? "Saved" : "Unsaved changes"}
              </span>
              <Button
                isDisabled={scenario === "conflict"}
                onPress={() => dispatch({ type: "notebook-save" })}
              >
                Save
              </Button>
              <Button
                variant="primary"
                isDisabled={model.notebookStatus === "running"}
                onPress={() => dispatch({ type: "notebook-run" })}
              >
                Run all
              </Button>
            </>
          }
        />
        <div className="editor-toolbar">
          <Badge tone="success">Python · Ready</Badge>
          <span>Retail analysis environment</span>
          <Button variant="quiet" onPress={() => inspect("catalog")}>
            Browse source data
          </Button>
        </div>
        <div className="notebook-body">
          {scenario === "conflict" && (
            <Notice title="A newer notebook version exists" tone="warning">
              Your edits are retained.{" "}
              <Button onPress={() => inspect("discard")}>Review conflict</Button>
            </Notice>
          )}
          <div className="markdown-cell">
            <span className="cell-number">1</span>
            <h2>October revenue by region</h2>
            <p>
              Compare net revenue across the four sales regions. All amounts below are normalized to
              USD.
            </p>
            <Link to="/catalog/orders">Source: retail.commerce.orders</Link>
          </div>
          <div className="code-cell">
            <div className="cell-toolbar">
              <span>2 · Python</span>
              <span>
                {model.notebookStatus === "complete" ? "Completed · sample execution" : "Code"}
              </span>
            </div>
            <textarea
              aria-label="Notebook Python cell"
              spellCheck={false}
              value={model.notebook}
              onChange={(event) => dispatch({ type: "notebook-edit", value: event.target.value })}
            />
          </div>
          {model.notebookStatus === "running" && (
            <Notice title="Running sample cell…">Execution is simulated in this prototype.</Notice>
          )}
          {model.notebookStatus === "unsupported" && (
            <Notice title="This cell cannot run in the prototype" tone="warning">
              Only the provided sample is supported.{" "}
              <Button onPress={() => dispatch({ type: "notebook-edit", value: notebookCode })}>
                Restore sample cell
              </Button>
            </Notice>
          )}
          {model.notebookStatus === "complete" && (
            <div className="cell-output">
              <RevenueTable />
              <RevenueChart />
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
