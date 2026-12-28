import { columns, datasets, orders } from "../data";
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
import { CatalogTree } from "./catalog-tree";
import { ResourceName } from "./resources";

export function Catalog({ route, inspect, query, setQuery }: PageProps) {
  const item = datasets.find((value) => value.id === route.id);
  if (item && item.id !== "orders")
    return (
      <div className="split-layout">
        <CatalogTree active={item.id} />
        <div className="split-content">
          <Header
            eyebrow={<Link to="/catalog">Catalog / retail / commerce</Link>}
            title={item.name}
            description={item.description}
          />
          <div className="content-pad">
            <Details
              values={[
                ["Type", item.type],
                ["Rows", item.rows],
                ["Updated", item.updated],
              ]}
            />
            <Notice title="Context sample">
              This object demonstrates catalog browsing and long content. The complete schema,
              preview and query journey is available for <Link to="/catalog/orders">orders</Link>.
            </Notice>
          </div>
        </div>
      </div>
    );
  return (
    <div className="split-layout">
      <CatalogTree active={route.id} />
      <div className="split-content">
        {route.id === "finance" ? (
          <>
            <Header
              eyebrow="Catalog"
              title="Finance"
              description="This data is restricted to Finance reviewers."
            />
            <div className="content-pad">
              <Notice title="Access denied" tone="warning">
                Your sample identity cannot read this catalog.{" "}
                <Button variant="quiet" onPress={() => inspect("access")}>
                  View access explanation
                </Button>
              </Notice>
            </div>
          </>
        ) : item ? (
          <>
            <Header
              eyebrow={
                <>
                  <Link to="/catalog">Catalog</Link>
                  <span>/</span>retail<span>/</span>commerce
                </>
              }
              title={item.name}
              description={item.description}
              actions={
                <Link className="primary-link" to="/sql/revenue">
                  Open in SQL <Icon name="arrow" size={16} />
                </Link>
              }
            />
            <Tabs
              base={`/catalog/${item.id}`}
              value={route.tab}
              items={["Overview", "Sample data", "Lineage", "Access"]}
            />
            {route.tab === "sample-data" ? (
              <div className="content-pad">
                <div className="section-title">
                  <h2>Sample data</h2>
                  <span className="muted">5 fictional rows · Read-only preview</span>
                </div>
                {item.id === "orders" ? (
                  <Table
                    label="Order sample"
                    headers={columns.map((value) => value[0] as string)}
                    rows={orders.map((row) => ({ key: row[0] as string, cells: row }))}
                  />
                ) : (
                  <Empty title="Sample not included">
                    This prototype provides row previews for orders.{" "}
                    <Link to="/catalog/orders?tab=sample-data">Open the orders sample</Link>.
                  </Empty>
                )}
              </div>
            ) : route.tab === "lineage" ? (
              <div className="content-pad">
                <h2>Source and downstream use</h2>
                <p className="muted">Declared relationships in the sample workspace.</p>
                <div className="lineage">
                  <Link to="/jobs/revenue-refresh">Daily revenue refresh</Link>
                  <Icon name="arrow" />
                  <strong>{item.name}</strong>
                  <Icon name="arrow" />
                  <Link to="/sql/revenue">Revenue by region</Link>
                </div>
                <Link to="/workspace/revenue-notebook">Open the connected analysis notebook</Link>
              </div>
            ) : route.tab === "access" ? (
              <div className="content-pad">
                <h2>Access to this table</h2>
                <Table
                  label="Table access"
                  headers={["Principal", "Access", "Source"]}
                  rows={[
                    {
                      key: "a",
                      cells: ["Retail analysts", "Read data", "Commerce catalog policy"],
                    },
                    {
                      key: "b",
                      cells: ["Revenue refresh service", "Publish data", "Reviewed workload grant"],
                    },
                  ]}
                />
                <Button variant="quiet" onPress={() => inspect("policy")}>
                  Inspect governing policy
                </Button>
              </div>
            ) : (
              <div className="detail-columns">
                <section>
                  <div className="section-title">
                    <h2>Columns</h2>
                    <span className="muted">
                      {item.id === "orders" ? "7 columns" : "Preview available for orders"}
                    </span>
                  </div>
                  {item.id === "orders" ? (
                    <Table
                      label="Order schema"
                      headers={["Column", "Type", "Description", "Nullable"]}
                      rows={columns.map((row) => ({
                        key: row[0] as string,
                        cells: [
                          <code key="name">{row[0]}</code>,
                          <code key="type">{row[1]}</code>,
                          row[2],
                          row[3],
                        ],
                      }))}
                    />
                  ) : (
                    <Empty title="Explore the reference table">
                      Use <Link to="/catalog/orders">orders</Link> to review the complete schema and
                      analysis journey.
                    </Empty>
                  )}
                  <div className="related">
                    <h3>Related work</h3>
                    <Link to="/sql/revenue">Revenue by region</Link>
                    <Link to="/workspace/revenue-notebook">October revenue analysis</Link>
                  </div>
                </section>
                <aside className="detail-aside">
                  <Badge tone="success">Available</Badge>
                  <Details
                    values={[
                      ["Type", item.type],
                      ["Rows", item.rows],
                      ["Updated", item.updated],
                      ["Steward", "Retail data team"],
                      [
                        "Source job",
                        <Link key="job" to="/jobs/revenue-refresh">
                          Daily revenue refresh
                        </Link>,
                      ],
                    ]}
                  />
                  <Button variant="quiet" onPress={() => inspect("metadata")}>
                    Technical details
                  </Button>
                </aside>
              </div>
            )}
          </>
        ) : (
          <>
            <Header
              eyebrow="Data"
              title="Catalog"
              description="Discover governed data and understand how it is used."
            />
            <div className="content-pad">
              <Filter value={query} onChange={setQuery} placeholder="Search catalog objects">
                <Badge>retail.commerce</Badge>
              </Filter>
              <Table
                label="Catalog objects"
                headers={["Name", "Type", "Description", "Rows", "Updated"]}
                rows={datasets
                  .filter((item) => item.name.includes(query.toLowerCase()))
                  .map((item) => ({
                    key: item.id,
                    cells: [
                      <ResourceName
                        key="name"
                        name={item.name}
                        kind="Table"
                        to={`/catalog/${item.id}`}
                      />,
                      item.type,
                      item.description,
                      item.rows,
                      item.updated,
                    ],
                  }))}
              />
            </div>
          </>
        )}
      </div>
    </div>
  );
}
