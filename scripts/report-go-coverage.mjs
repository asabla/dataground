import { createReadStream } from "node:fs";
import { readFile } from "node:fs/promises";
import { createInterface } from "node:readline";

export async function collectCoverage(events) {
  const packages = new Map();
  for await (const line of events) {
    if (line.trim() === "") continue;
    const event = JSON.parse(line);
    if (!event.Package) continue;
    let summary = packages.get(event.Package);
    if (!summary) {
      summary = { status: "incomplete", percent: undefined, skipped: [], failed: [] };
      packages.set(event.Package, summary);
    }
    if (event.Test) {
      if (event.Action === "skip") summary.skipped.push(event.Test);
      if (event.Action === "fail") summary.failed.push(event.Test);
      continue;
    }
    if (["pass", "fail", "skip"].includes(event.Action)) summary.status = event.Action;
    if (event.Action === "output") {
      const match = /^coverage: ([0-9]+(?:\.[0-9]+)?)% of statements\s*$/u.exec(event.Output);
      if (match) summary.percent = Number(match[1]);
    }
  }
  return packages;
}

function code(value) {
  // Test names are supplied by Go and can contain Markdown punctuation.
  return `\`${value.replaceAll("`", "'").replaceAll("|", "&#124;")}\``;
}

export function formatCoverage(packages, baseline) {
  const names = [...new Set([...packages.keys(), ...Object.keys(baseline)])].sort();
  const lines = [
    "## Go statement coverage",
    "",
    "Measured by the focused Go test job. The verification and conformance jobs exercise provisioned backends and separately configured integrations.",
    "",
    "| Package | Measured | Initial baseline | Minimum | Tests | Skipped |",
    "| --- | ---: | ---: | ---: | --- | ---: |",
  ];
  const skipped = [];
  const failures = [];
  for (const name of names) {
    const result = packages.get(name);
    const gate = baseline[name];
    const current = result?.percent;
    const status = result?.status ?? "missing";
    const percent = current === undefined ? "unmeasured" : `${current.toFixed(1)}%`;
    lines.push(
      `| ${code(name)} | ${percent} | ${gate ? `${gate.baseline}%` : "—"} | ${gate ? `${gate.minimum}%` : "—"} | ${status} | ${result?.skipped.length ?? 0} |`,
    );
    for (const test of result?.skipped ?? []) skipped.push(`- ${code(`${name}/${test}`)}`);
    if (status === "fail" || status === "incomplete") {
      failures.push(`- ${code(name)} tests ${status === "fail" ? "failed" : "did not finish"}.`);
    }
    for (const test of result?.failed ?? []) failures.push(`- ${code(`${name}/${test}`)} failed.`);
    if (gate && (status !== "pass" || current === undefined || current < gate.minimum)) {
      failures.push(
        `- ${code(name)} requires a passing test result with at least ${gate.minimum}% coverage.`,
      );
    }
  }
  if (names.length === 0) failures.push("- The test run produced no package results.");
  lines.push("", "### Skipped tests", "", ...(skipped.length ? skipped.sort() : ["None."]));
  if (failures.length) lines.push("", "### Verification failures", "", ...failures);
  return { markdown: `${lines.join("\n")}\n`, ok: failures.length === 0 };
}

if (import.meta.main) {
  const [, , eventsFile] = process.argv;
  if (!eventsFile) throw new Error("Usage: node scripts/report-go-coverage.mjs <go-test.json>");
  const baseline = JSON.parse(
    await readFile(new URL("./go-coverage-baseline.json", import.meta.url), "utf8"),
  );
  const events = createInterface({ input: createReadStream(eventsFile), crlfDelay: Infinity });
  const result = formatCoverage(await collectCoverage(events), baseline);
  process.stdout.write(result.markdown);
  if (!result.ok) process.exitCode = 1;
}
