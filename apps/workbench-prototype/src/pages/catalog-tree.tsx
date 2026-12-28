import { datasets } from "../data";
import { Icon, Link } from "../ui";

export function CatalogTree({ active = "" }: { active?: string }) {
  return (
    <aside className="resource-tree" aria-label="Catalog browser">
      <div className="tree-heading">
        <Icon name="catalog" /> Catalog explorer
      </div>
      <details open>
        <summary>retail</summary>
        <details open>
          <summary>commerce</summary>
          {datasets.map((item) => (
            <Link
              key={item.id}
              to={`/catalog/${item.id}`}
              className={active === item.id ? "selected" : ""}
            >
              <Icon name="catalog" size={15} />
              <span>{item.name}</span>
            </Link>
          ))}
        </details>
        <details>
          <summary>operations</summary>
          <Link to="/jobs/revenue-refresh">
            <Icon name="jobs" size={15} /> Daily revenue refresh
          </Link>
        </details>
      </details>
      <Link className="tree-restricted" to="/catalog/finance">
        <Icon name="admin" size={15} /> finance <small>Restricted</small>
      </Link>
      <div className="tree-footer">
        Catalogs are shared resources.
        <br />
        Access is checked per object.
      </div>
    </aside>
  );
}
