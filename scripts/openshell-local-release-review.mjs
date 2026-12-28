import { execFile } from "node:child_process";
import { lstat, mkdtemp, readdir, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { promisify } from "node:util";
import { verifyReleaseReceipt } from "./openshell-local-release-receipt.mjs";

const root = resolve(import.meta.dirname, "..");
const repository = "asabla/dataground";
const workflow = ".github/workflows/openshell-local-release.yml";
const exec = promisify(execFile);

function validRunID(value) {
  return typeof value === "string" && /^[1-9][0-9]{0,19}$/u.test(value);
}

function validAttempt(value) {
  return typeof value === "string" && /^[1-9][0-9]{0,9}$/u.test(value);
}

// GitHub metadata must be retrieved independently of the receipt being reviewed.
// PR runs deliberately cannot become the reviewed main-branch reference.
export function requireMainAttempt(run, path, runID, attempt, sourceRevision) {
  if (
    !validRunID(runID) ||
    !validAttempt(attempt) ||
    typeof sourceRevision !== "string" ||
    !/^[a-f0-9]{40}$/u.test(sourceRevision) ||
    String(run?.id) !== runID ||
    String(run?.run_attempt) !== attempt ||
    run?.repository?.full_name !== repository ||
    run?.head_repository?.full_name !== repository ||
    run?.path !== path ||
    run?.event !== "push" ||
    run?.head_branch !== "main" ||
    run?.head_sha !== sourceRevision ||
    run?.status !== "completed" ||
    run?.conclusion !== "success"
  ) {
    throw new Error("review requires a successful exact main-branch workflow attempt");
  }
}

export function requireSuccessfulSteps(job, names) {
  if (
    job?.status !== "completed" ||
    job.conclusion !== "success" ||
    !Array.isArray(job.steps) ||
    !names.every((name) => {
      const matches = job.steps.filter((step) => step.name === name);
      return (
        matches.length === 1 &&
        matches[0].status === "completed" &&
        matches[0].conclusion === "success"
      );
    })
  ) {
    throw new Error("review requires unique, successful workflow steps");
  }
}

export function reviewedReleaseRun(run, jobs, runID, attempt, sourceRevision) {
  requireMainAttempt(run, workflow, runID, attempt, sourceRevision);
  const job = jobs?.jobs?.length === 1 && jobs.total_count === 1 ? jobs.jobs[0] : null;
  if (
    job?.name !== "local-release" ||
    String(job.run_id) !== runID ||
    String(job.run_attempt) !== attempt ||
    job.head_sha !== sourceRevision
  ) {
    throw new Error("local release review requires the exact completed smoke and publication job");
  }
  requireSuccessfulSteps(job, [
    "Exercise the checked release with synthetic credentials",
    "Record successful local release smoke",
    "Upload local release smoke receipt",
  ]);
  return { sourceRevision, runID, attempt, event: "push" };
}

async function command(program, args) {
  const { stdout } = await exec(program, args, {
    cwd: root,
    maxBuffer: 1024 * 1024,
    timeout: 60_000,
  });
  return stdout;
}

export async function githubJSON(path) {
  return JSON.parse(await command("gh", ["api", path]));
}

async function review(runID, attempt) {
  if (!validRunID(runID) || !validAttempt(attempt)) {
    throw new Error("usage: openshell-local-release-review.mjs <run-id> <attempt>");
  }
  if ((await command("git", ["status", "--porcelain", "--untracked-files=no"])) !== "") {
    throw new Error("review requires a clean tracked checkout at the recorded revision");
  }
  const revision = (await command("git", ["rev-parse", "HEAD"])).trim();
  const endpoint = `repos/${repository}/actions/runs/${runID}/attempts/${attempt}`;
  const [run, jobs] = await Promise.all([githubJSON(endpoint), githubJSON(`${endpoint}/jobs`)]);
  const expected = reviewedReleaseRun(run, jobs, runID, attempt, revision);
  const directory = await mkdtemp(join(tmpdir(), "dg-release-review-"));
  try {
    await command("gh", [
      "run",
      "download",
      runID,
      "--repo",
      repository,
      "--name",
      `openshell-local-release-smoke-v1-attempt-${attempt}`,
      "--dir",
      directory,
    ]);
    const filename = "openshell-local-release-receipt.json";
    const entries = await readdir(directory);
    const path = join(directory, filename);
    if (entries.length !== 1 || entries[0] !== filename) {
      throw new Error("local release artifact does not contain exactly one receipt");
    }
    const info = await lstat(path);
    if (!info.isFile() || info.size > 4096) {
      throw new Error("local release artifact is not a bounded receipt file");
    }
    await verifyReleaseReceipt(await readFile(path), expected);
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
}

if (import.meta.main) {
  try {
    if (process.argv.length !== 4) {
      throw new Error("usage: openshell-local-release-review.mjs <run-id> <attempt>");
    }
    await review(process.argv[2], process.argv[3]);
    console.log(
      "Main-branch local release smoke receipt verified; not credential or runtime certification.",
    );
  } catch {
    // Do not relay provider command output or upstream diagnostics.
    console.error(
      "Local release review failed. Check the exact successful main-branch run, attempt, artifact and checkout.",
    );
    process.exitCode = 1;
  }
}
