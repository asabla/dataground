import type { PageProps } from "../types";
import { Details, Header, Icon, Link, Notice } from "../ui";
import { ResourceTable } from "./resources";
import { runLabel } from "./run-status";

export function Home({ model }: PageProps) {
  return (
    <>
      <Header
        eyebrow="Workspace"
        title="Retail operations"
        description="Find data, continue an analysis, and review work that needs attention."
        actions={
          <Link className="primary-link" to="/sql/revenue">
            <Icon name="plus" /> New query
          </Link>
        }
      />
      <div className="home-layout">
        <div>
          <section className="home-section">
            <div className="section-title">
              <h2>Needs attention</h2>
              <Link to="/jobs?tab=runs">
                View runs <Icon name="arrow" size={14} />
              </Link>
            </div>
            {!model.jobRepaired && (
              <Link to="/runs/daily-refresh" className="attention-row">
                <span className="status-symbol critical">!</span>
                <div>
                  <strong>Daily revenue refresh failed</strong>
                  <p>Validate totals · Missing currency column · Today, 09:00</p>
                </div>
                <Icon name="chevron" />
              </Link>
            )}
            {["question", "approval"].includes(model.run) && (
              <Link to="/runs/agent-review" className="attention-row">
                <span className="status-symbol waiting">?</span>
                <div>
                  <strong>
                    {model.agentName} needs {model.run === "question" ? "an answer" : "approval"}
                  </strong>
                  <p>October revenue summary · {runLabel(model)}</p>
                </div>
                <Icon name="chevron" />
              </Link>
            )}
            {model.jobRepaired && !["question", "approval"].includes(model.run) && (
              <Notice title="You are all caught up" tone="success">
                No decisions are pending in this sample workspace.
              </Notice>
            )}
          </section>
          <section className="home-section">
            <div className="section-title">
              <h2>Recent work</h2>
              <Link to="/workspace">
                Open workspace <Icon name="arrow" size={14} />
              </Link>
            </div>
            <ResourceTable saved={model.savedQuery} />
          </section>
        </div>
        <aside className="home-aside">
          <h2>Start with your data</h2>
          <p>Explore the commerce catalog and follow a result from source to saved analysis.</p>
          <Link className="shortcut" to="/catalog/orders">
            <Icon name="catalog" />
            <span>
              Explore orders<small>Schema and sample data</small>
            </span>
            <Icon name="chevron" />
          </Link>
          <Link className="shortcut" to="/workspace/revenue-notebook">
            <Icon name="notebook" />
            <span>
              Revenue notebook<small>Code and results together</small>
            </span>
            <Icon name="chevron" />
          </Link>
          <Link className="shortcut" to="/agents/revenue">
            <Icon name="agents" />
            <span>
              Build an agent<small>Configure, publish and run</small>
            </span>
            <Icon name="chevron" />
          </Link>
          <hr />
          <h3>Workspace context</h3>
          <Details
            values={[
              ["Organization", "Northstar Retail"],
              ["Workspace", "Retail operations"],
              ["Sample identity", "Alex Morgan · Analyst & builder"],
            ]}
          />
        </aside>
      </div>
    </>
  );
}
