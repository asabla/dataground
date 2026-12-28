import assert from "node:assert/strict";
import { test } from "node:test";

import { collectCoverage, formatCoverage } from "./report-go-coverage.mjs";

const pkg = "example/app";
const baseline = { [pkg]: { baseline: 70.5, minimum: 70 } };

async function report(events) {
  const json = events.map((event) => JSON.stringify({ Package: pkg, ...event }));
  return formatCoverage(await collectCoverage(json), baseline);
}

test("reports package statement coverage and each skipped test", async () => {
  const result = await report([
    { Action: "output", Output: "coverage: 70.0% of statements\n" },
    { Action: "skip", Test: "TestDatabaseIntegration" },
    { Action: "output", Test: "TestSubprocess", Output: "coverage: 12.0% of statements\n" },
    { Action: "pass" },
  ]);
  assert.equal(result.ok, true);
  assert.match(result.markdown, /\| 70\.0% \| 70\.5% \| 70% \| pass \| 1 \|/u);
  assert.match(result.markdown, /TestDatabaseIntegration/u);
});

test("fails if a required package is unmeasured, incomplete, failed or below its floor", async () => {
  for (const events of [
    [],
    [{ Action: "pass" }],
    [{ Action: "output", Output: "coverage: 100.0% of statements\n" }],
    [{ Action: "output", Output: "coverage: 100.0% of statements\n" }, { Action: "fail" }],
    [{ Action: "output", Output: "coverage: 69.9% of statements\n" }, { Action: "pass" }],
  ]) {
    const result = await report(events);
    assert.equal(result.ok, false);
    assert.match(result.markdown, /Verification failures/u);
  }
});
