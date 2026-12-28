import type { Model } from "../model";
import { Badge, Link, Table } from "../ui";
import { runLabel, runTone } from "./run-status";

export function RunTable({
  model,
  onlyAgent = false,
  filter = "all",
}: {
  model: Model;
  onlyAgent?: boolean;
  filter?: string;
}) {
  const rows = [
    ...(!onlyAgent
      ? [
          {
            key: "job",
            state: model.jobRepaired ? "succeeded" : "failed",
            cells: [
              <Link key="n" to="/runs/daily-refresh">
                Daily revenue refresh
              </Link>,
              "Job",
              <Badge key="s" tone={model.jobRepaired ? "success" : "critical"}>
                {model.jobRepaired ? "Succeeded after repair" : "Failed"}
              </Badge>,
              "Today, 09:00",
              model.jobRepaired ? "47 s" : "22 s",
              "Schedule",
            ],
          },
        ]
      : []),
    {
      key: "agent",
      state: ["question", "approval"].includes(model.run) ? "waiting" : model.run,
      cells: [
        <Link key="n" to="/runs/agent-review">
          October revenue summary
        </Link>,
        "Agent",
        <Badge key="s" tone={runTone(model)}>
          {runLabel(model)}
        </Badge>,
        model.runStarted ? "Just now" : "Today, 09:30",
        "Waiting / observed",
        "Alex Morgan",
      ],
    },
    {
      key: "previous",
      state: "succeeded",
      cells: [
        <Link key="n" to="/runs/previous-summary">
          October revenue summary (previous run)
        </Link>,
        "Agent",
        <Badge key="s" tone="success">
          Succeeded
        </Badge>,
        "Yesterday, 16:30",
        "1 m 12 s",
        "Alex Morgan",
      ],
    },
  ].filter((row) => filter === "all" || row.state === filter);
  return (
    <Table
      label="Run history"
      headers={["Run", "Type", "State", "Started", "Duration", "Started by"]}
      rows={rows}
    />
  );
}
