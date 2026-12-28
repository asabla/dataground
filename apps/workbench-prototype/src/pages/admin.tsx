import type { PageProps } from "../types";
import { Badge, Button, Details, Filter, Header, Link, Notice, Table, Tabs } from "../ui";

export function Admin({ route, query, setQuery, inspect }: PageProps) {
  return (
    <>
      <Header
        eyebrow="Administration"
        title="Workspace administration"
        description="Inspect access, runtime readiness, and recorded decisions."
      />
      <Tabs
        base="/admin"
        value={route.tab}
        items={["Access", "Policies", "Environments", "Capacity", "Audit", "Installation"]}
      />
      <div className="content-pad">
        {route.tab === "policies" ? (
          <>
            <h2>Access policies</h2>
            <Table
              label="Policy summaries"
              headers={["Policy", "Scope", "Effect", "Details"]}
              rows={[
                {
                  key: "commerce",
                  cells: [
                    "Commerce analyst access",
                    "Retail operations / commerce",
                    "Read data",
                    <Button key="details" variant="quiet" onPress={() => inspect("policy")}>
                      Inspect policy
                    </Button>,
                  ],
                },
                {
                  key: "finance",
                  cells: [
                    "Finance reviewer access",
                    "finance catalog",
                    "Restricted to Finance reviewers",
                    <Button key="details" variant="quiet" onPress={() => inspect("access")}>
                      Inspect restriction
                    </Button>,
                  ],
                },
              ]}
            />
            <p className="muted">
              Read-only sample summaries. Policy authoring requires a reviewed public contract.
            </p>
          </>
        ) : route.tab === "installation" ? (
          <>
            <h2>Installation settings</h2>
            <Details
              values={[
                ["Installation", "Northstar Retail · Fictional"],
                ["Available modules", "Workspace, Catalog, SQL, Agents, Jobs, Artifacts"],
                ["Identity", "Sample identity only"],
                ["Deployment profile", "Design preview; no production readiness claim"],
              ]}
            />
            <Notice title="Operator configuration is separate">
              Identity providers, infrastructure and runtime credentials are not configured through
              this preview.
            </Notice>
          </>
        ) : route.tab === "environments" ? (
          <>
            <h2>Execution environments</h2>
            <Table
              label="Environments"
              headers={["Name", "Purpose", "Readiness", "Action"]}
              rows={[
                {
                  key: "sql",
                  cells: [
                    "Shared SQL",
                    "Interactive analysis",
                    <Badge key="s" tone="success">
                      Ready
                    </Badge>,
                    <Button key="a" variant="quiet" onPress={() => inspect("sql-runtime")}>
                      Inspect readiness
                    </Button>,
                  ],
                },
                {
                  key: "agent",
                  cells: [
                    "Legacy agent environment",
                    "Agent execution",
                    <Badge key="s" tone="warning">
                      Degraded
                    </Badge>,
                    <Button key="a" variant="quiet" onPress={() => inspect("runtime")}>
                      Inspect readiness
                    </Button>,
                  ],
                },
              ]}
            />
          </>
        ) : route.tab === "capacity" ? (
          <>
            <h2>Capacity evidence</h2>
            <Notice title="No capacity evidence in this prototype">
              A deployment must report an observed, certified envelope before this view can show
              capacity or utilization. No synthetic health percentage is displayed.
            </Notice>
            <Link to="/admin?tab=environments">Inspect environment readiness</Link>
          </>
        ) : route.tab === "audit" ? (
          <>
            <h2>Recent decisions</h2>
            <Table
              label="Administration audit"
              headers={["Time", "Action", "Actor", "Decision", "Resource"]}
              rows={[
                {
                  key: "1",
                  cells: [
                    "09:42",
                    "Read table",
                    "Alex Morgan",
                    "Allowed",
                    "retail.commerce.orders",
                  ],
                },
                {
                  key: "2",
                  cells: [
                    "09:41",
                    "Read catalog",
                    "Alex Morgan",
                    "Denied",
                    <Link key="f" to="/catalog/finance">
                      finance
                    </Link>,
                  ],
                },
              ]}
            />
          </>
        ) : (
          <>
            <Filter value={query} onChange={setQuery} placeholder="Search principals" />
            <Table
              label="Workspace principals"
              headers={["Principal", "Role", "Scope", "Action"]}
              rows={[
                {
                  key: "alex",
                  cells: [
                    "Alex Morgan",
                    "Analyst & builder",
                    "Retail operations",
                    <Button key="a" variant="quiet" onPress={() => inspect("access")}>
                      Inspect access
                    </Button>,
                  ],
                },
                {
                  key: "retail",
                  cells: [
                    "Retail data team",
                    "Publisher",
                    "Commerce catalog",
                    <Button key="a" variant="quiet" onPress={() => inspect("policy")}>
                      Inspect policy
                    </Button>,
                  ],
                },
              ].filter((row) => String(row.cells[0]).toLowerCase().includes(query.toLowerCase()))}
            />
            <div className="related">
              <h3>Understand a restriction</h3>
              <Link to="/catalog/finance">Finance catalog · Access denied</Link>
            </div>
          </>
        )}
      </div>
    </>
  );
}
