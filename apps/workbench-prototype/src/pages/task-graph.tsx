import type { Inspector } from "../types";
import { Icon } from "../ui";

export function TaskGraph({
  repaired,
  inspect,
}: {
  repaired: boolean;
  inspect: (panel: Inspector) => void;
}) {
  return (
    <section
      className="task-graph"
      aria-label="Task dependencies: Read orders, then Validate totals, then Publish summary"
    >
      <div className="task-node success">
        <Icon name="catalog" />
        <strong>Read orders</strong>
        <span>Succeeded · 18 s</span>
      </div>
      <Icon name="arrow" />
      <button
        type="button"
        className={`task-node ${repaired ? "success" : "failure"}`}
        onClick={() => inspect("task")}
      >
        <Icon name="sql" />
        <strong>Validate totals</strong>
        <span>{repaired ? "Succeeded · 4 s" : "Failed · 4 s"}</span>
        <small>Inspect task</small>
      </button>
      <Icon name="arrow" />
      <div className={`task-node ${repaired ? "success" : ""}`}>
        <Icon name="artifacts" />
        <strong>Publish summary</strong>
        <span>{repaired ? "Succeeded · 25 s" : "Not run · Dependency failed"}</span>
      </div>
    </section>
  );
}
