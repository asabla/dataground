import { money, revenue } from "../data";
import { Table } from "../ui";

export function RevenueTable() {
  return (
    <Table
      label="Revenue by region"
      headers={["Region", "Orders", "Net revenue (USD)"]}
      rows={revenue.map((row) => ({
        key: row.region,
        cells: [
          row.region,
          row.orders.toLocaleString("en-US"),
          <strong key="value">{money(row.revenue)}</strong>,
        ],
      }))}
    />
  );
}

export function RevenueChart() {
  return (
    <figure className="bar-chart">
      <figcaption>
        October net revenue by region <span>USD</span>
      </figcaption>
      {revenue.map((row) => (
        <div className="bar-row" key={row.region}>
          <span>{row.region}</span>
          <div className="bar-track">
            <div style={{ width: `${(row.revenue / 284350) * 100}%` }} />
          </div>
          <strong>{money(row.revenue)}</strong>
        </div>
      ))}
      <p>Source: retail.commerce.orders · October 2026 · Fictional sample</p>
    </figure>
  );
}
