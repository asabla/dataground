import { resources } from "../data";
import { Icon, Link, Table } from "../ui";

export function ResourceName({ name, kind, to }: { name: string; kind: string; to: string }) {
  return (
    <Link to={to} className="resource-name">
      <Icon
        name={
          kind === "Table"
            ? "catalog"
            : kind === "Notebook"
              ? "notebook"
              : kind === "SQL query"
                ? "sql"
                : kind === "Job"
                  ? "jobs"
                  : kind === "Agent service"
                    ? "agents"
                    : "artifacts"
        }
      />
      <span>{name}</span>
    </Link>
  );
}

export function ResourceTable({
  query = "",
  workspace = false,
  saved = false,
}: {
  query?: string;
  workspace?: boolean;
  saved?: boolean;
}) {
  const items = resources.filter(
    (item) =>
      (!workspace || ["SQL query", "Notebook"].includes(item.kind)) &&
      `${item.name} ${item.kind}`.toLowerCase().includes(query.toLowerCase()),
  );
  return (
    <Table
      label={workspace ? "Workspace files" : "Recent resources"}
      headers={["Name", "Type", "Location", "Last opened"]}
      rows={items.map((item) => ({
        key: item.to,
        cells: [
          <ResourceName key="name" {...item} />,
          item.kind,
          item.path,
          saved && item.kind === "SQL query" ? "Just saved" : item.updated,
        ],
      }))}
    />
  );
}
