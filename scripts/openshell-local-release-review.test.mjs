import assert from "node:assert/strict";
import { test } from "node:test";
import { reviewedReleaseRun } from "./openshell-local-release-review.mjs";

const revision = "a".repeat(40);
const runID = "123456789";
const attempt = "1";
const run = {
  id: Number(runID),
  run_attempt: 1,
  repository: { full_name: "asabla/dataground" },
  head_repository: { full_name: "asabla/dataground" },
  path: ".github/workflows/openshell-local-release.yml",
  event: "push",
  head_branch: "main",
  head_sha: revision,
  status: "completed",
  conclusion: "success",
};
const job = {
  name: "local-release",
  head_sha: revision,
  run_id: Number(runID),
  run_attempt: 1,
  status: "completed",
  conclusion: "success",
  steps: [
    "Exercise the checked release with synthetic credentials",
    "Record successful local release smoke",
    "Upload local release smoke receipt",
  ].map((name) => ({ name, status: "completed", conclusion: "success" })),
};
const jobs = { total_count: 1, jobs: [job] };

test("review binds independently sourced successful main workflow and exact attempt", () => {
  assert.deepEqual(reviewedReleaseRun(run, jobs, runID, attempt, revision), {
    sourceRevision: revision,
    runID,
    attempt,
    event: "push",
  });
});

test("review rejects untrusted run or substituted revision and attempt", () => {
  for (const changes of [
    { id: 123 },
    { run_attempt: 2 },
    { repository: { full_name: "other/dataground" } },
    { head_repository: { full_name: "other/dataground" } },
    { path: ".github/workflows/ci.yml" },
    { event: "pull_request" },
    { head_branch: "feature" },
    { head_sha: "b".repeat(40) },
    { status: "in_progress" },
    { conclusion: "failure" },
  ]) {
    assert.throws(() => reviewedReleaseRun({ ...run, ...changes }, jobs, runID, attempt, revision));
  }
});

test("review rejects failed, partial, skipped or ambiguous jobs", () => {
  for (const changes of [
    { name: "verify" },
    { head_sha: "b".repeat(40) },
    { steps: [...job.steps, { ...job.steps[0], conclusion: "skipped" }] },
    { run_id: 123 },
    { run_attempt: 2 },
    { status: "in_progress" },
    { conclusion: "failure" },
    { steps: job.steps.slice(0, 2) },
    { steps: job.steps.map((step) => ({ ...step, conclusion: "skipped" })) },
  ]) {
    assert.throws(() =>
      reviewedReleaseRun(
        run,
        { ...jobs, jobs: [{ ...job, ...changes }] },
        runID,
        attempt,
        revision,
      ),
    );
  }
  assert.throws(() =>
    reviewedReleaseRun(run, { total_count: 2, jobs: [job, job] }, runID, attempt, revision),
  );
});
