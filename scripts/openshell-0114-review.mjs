import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import {
  githubJSON,
  requireMainAttempt,
  requireSuccessfulSteps,
  reviewedReleaseRun,
} from "./openshell-local-release-review.mjs";
import { qualificationContract, verifyReceipt } from "./openshell-qualification.mjs";

// Select attempts independently of the files they produced. Only the smoke
// and qualification workflows have receipts. The native job has CI logs.
const revision = "69137f9a3cd88d676c91f5cd1a095fe9467d087b";
const repository = "asabla/dataground";
const qualificationPath = ".github/workflows/openshell-0114-qualification.yml";
const smoke = {
  run: 52326171935,
  job: 161833149291,
  file: "smoke.json",
  sha256: "cdccb507bcbe324c616152b21b0e490e310a263df2a60523abc564b316c98b51",
};
const qualification = {
  run: 52326171934,
  job: 161833149369,
  file: "receipt.json",
  sha256: "46321513ca95a387071193104c5c804e453f471209d9169def0f4350f43f2d84",
};
const native = { run: 52326171974, job: 161833150181 };

async function retained({ file, sha256 }) {
  const bytes = await readFile(
    new URL(`../deploy/openshell/evidence/0.1.14-69137f9a/${file}`, import.meta.url),
  );
  if (createHash("sha256").update(bytes).digest("hex") !== sha256) {
    throw new Error("retained receipt digest mismatch");
  }
  return JSON.parse(bytes);
}

export async function checkRetainedReceipts() {
  const release = await retained(smoke);
  const receipt = await retained(qualification);
  // A later upgrade can change the active smoke inputs. Compare the original
  // smoke bytes with the archived release contract, never today's local profile.
  const contract = await qualificationContract("0.1.14");
  if (
    release.sourceRevision !== revision ||
    release.runID !== String(smoke.run) ||
    release.attempt !== "1" ||
    release.event !== "push" ||
    release.release !== contract.envelope.openShellVersion ||
    release.candidateSHA256 !== contract.envelope.candidateSHA256 ||
    release.credentialSource !== "synthetic-only" ||
    release.credentialEvidenceAccepted !== false ||
    release.governedWorkerEligible !== false ||
    release.productionCertifiable !== false ||
    verifyReceipt(receipt, contract, {
      repository,
      revision,
      path: qualificationPath,
      runID: String(qualification.run),
      attempt: "1",
      event: "push",
    }).length !== 0
  )
    throw new Error("retained evidence does not match the reviewed release");
}

async function attempt(pin, read, count = 1) {
  const path = `repos/${repository}/actions/runs/${pin.run}/attempts/1`;
  const [run, jobs] = await Promise.all([read(path), read(`${path}/jobs`)]);
  if (
    jobs.total_count !== count ||
    !Array.isArray(jobs.jobs) ||
    jobs.jobs.length !== count ||
    jobs.jobs.some(
      (job) => job.run_id !== pin.run || job.run_attempt !== 1 || job.head_sha !== revision,
    )
  ) {
    throw new Error("workflow job provenance mismatch");
  }
  const job = jobs.jobs.find((job) => job.id === pin.job);
  if (!job) throw new Error("expected workflow job missing");
  return { run, jobs, job };
}

export async function checkWorkflowAttempts(read = githubJSON) {
  const local = await attempt(smoke, read);
  reviewedReleaseRun(local.run, local.jobs, String(smoke.run), "1", revision);

  const scan = await attempt(qualification, read);
  requireMainAttempt(scan.run, qualificationPath, String(qualification.run), "1", revision);
  if (scan.job.name !== "synthetic-credential-qualification / qualify")
    throw new Error("wrong qualification job");
  requireSuccessfulSteps(scan.job, [
    "Select archived qualification inputs",
    "Extract checksum-verified CLI",
    "Build and verify the external Docker driver and sandbox executable",
    "Produce and verify live synthetic evidence",
    "Require complete resource removal",
    "Upload verified qualification receipt",
  ]);

  const runtime = await attempt(native, read, 2);
  requireMainAttempt(
    runtime.run,
    ".github/workflows/codex-compatibility.yml",
    String(native.run),
    "1",
    revision,
  );
  const publication = runtime.jobs.jobs.find((job) => job.name === "publish-candidate");
  if (
    runtime.job.name !== "native-sandbox" ||
    publication?.id !== 161843944032 ||
    publication.status !== "completed" ||
    publication.conclusion !== "skipped"
  ) {
    throw new Error("expected an unpublished compatibility run");
  }
  requireSuccessfulSteps(runtime.job, [
    "Build the source-pinned experimental candidate",
    "Verify source transfer using the exact candidate helper",
    "Verify installed cleanup and change export helpers",
    "Verify sequential turns and questions with offline model fixtures",
    "Verify native commands and owned workspace export on OpenShell 0.1.14",
  ]);
}

if (import.meta.main) {
  try {
    await checkRetainedReceipts();
    await checkWorkflowAttempts();
    console.log(
      `Verified synthetic receipts and GitHub workflow attempts for ${revision}. Independent approval and signed runtime acceptance remain open.`,
    );
  } catch {
    console.error(
      "OpenShell 0.1.14 review failed. Check the retained files and GitHub Actions read access for all three attempts.",
    );
    process.exitCode = 1;
  }
}
