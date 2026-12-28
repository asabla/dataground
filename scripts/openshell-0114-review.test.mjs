import assert from "node:assert/strict";
import { test } from "node:test";
import { checkRetainedReceipts, checkWorkflowAttempts } from "./openshell-0114-review.mjs";

const revision = "69137f9a3cd88d676c91f5cd1a095fe9467d087b";
const repository = { full_name: "asabla/dataground" };
const success = { status: "completed", conclusion: "success" };

function attempt(id, workflow, jobID, name, steps) {
  const run = {
    ...success,
    id,
    path: `.github/workflows/${workflow}.yml`,
    run_attempt: 1,
    repository,
    head_repository: repository,
    event: "push",
    head_branch: "main",
    head_sha: revision,
  };
  const job = {
    ...success,
    id: jobID,
    name,
    run_id: id,
    run_attempt: 1,
    head_sha: revision,
    steps: steps.map((name) => ({ ...success, name })),
  };
  return { run, job };
}

function fixture() {
  const smoke = attempt(52326171935, "openshell-local-release", 161833149291, "local-release", [
    "Exercise the checked release with synthetic credentials",
    "Record successful local release smoke",
    "Upload local release smoke receipt",
  ]);
  const scan = attempt(
    52326171934,
    "openshell-0114-qualification",
    161833149369,
    "synthetic-credential-qualification / qualify",
    [
      "Select archived qualification inputs",
      "Extract checksum-verified CLI",
      "Build and verify the external Docker driver and sandbox executable",
      "Produce and verify live synthetic evidence",
      "Require complete resource removal",
      "Upload verified qualification receipt",
    ],
  );
  const native = attempt(52326171974, "codex-compatibility", 161833150181, "native-sandbox", [
    "Build the source-pinned experimental candidate",
    "Verify source transfer using the exact candidate helper",
    "Verify installed cleanup and change export helpers",
    "Verify sequential turns and questions with offline model fixtures",
    "Verify native commands and owned workspace export on OpenShell 0.1.14",
  ]);
  const publication = {
    ...native.job,
    name: "publish-candidate",
    id: 161843944032,
    conclusion: "skipped",
    steps: [],
  };
  const responses = new Map();
  for (const { run, job } of [smoke, scan, native]) {
    const path = `repos/asabla/dataground/actions/runs/${run.id}/attempts/1`;
    const jobs = job === native.job ? [job, publication] : [job];
    responses.set(path, run);
    responses.set(`${path}/jobs`, { total_count: jobs.length, jobs });
  }
  return { smoke, scan, native, publication, read: async (path) => responses.get(path) };
}

test("retained OpenShell 0.1.14 receipts match the same release and main revision", async () => {
  await checkRetainedReceipts();
  await checkWorkflowAttempts(fixture().read);
});

test("review rejects mixed attempts, skipped checks and unexpected publication", async () => {
  for (const change of [
    (f) => f.smoke.job.id++,
    (f) => (f.scan.run.event = "pull_request"),
    (f) => (f.scan.run.head_sha = "b".repeat(40)),
    (f) => f.scan.job.steps.splice(4, 1),
    (f) => f.scan.job.steps.push({ ...f.scan.job.steps[3], conclusion: "skipped" }),
    (f) => (f.native.job.head_sha = "b".repeat(40)),
    (f) => f.native.job.run_attempt++,
    (f) => (f.native.job.steps.at(-1).conclusion = "skipped"),
    (f) => (f.native.run.path = f.scan.run.path),
    (f) => (f.publication.conclusion = "success"),
  ]) {
    const f = fixture();
    change(f);
    await assert.rejects(checkWorkflowAttempts(f.read));
  }
});
