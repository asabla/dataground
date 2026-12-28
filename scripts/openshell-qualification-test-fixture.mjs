import { copyFile, cp, mkdir, mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, resolve } from "node:path";
import { candidatePath } from "./openshell-credential-candidate.mjs";

const source = resolve(import.meta.dirname, "..");
const deployPath = "deploy/openshell";
const snapshotPath = `${deployPath}/credential-evidence/0.1.12-inputs`;

export async function qualificationFixture() {
  const repositoryRoot = await mkdtemp(resolve(tmpdir(), "dg-qualification-"));
  const clean = () => rm(repositoryRoot, { recursive: true, force: true });
  try {
    await cp(resolve(source, snapshotPath), resolve(repositoryRoot, snapshotPath), {
      recursive: true,
    });
    await cp(resolve(source, snapshotPath), resolve(repositoryRoot, deployPath), {
      recursive: true,
    });
    for (const path of [
      candidatePath,
      ".github/workflows/openshell-local-release.yml",
      "scripts/openshell-local-release-test.sh",
    ]) {
      const file = resolve(repositoryRoot, path);
      await mkdir(dirname(file), { recursive: true });
      await copyFile(resolve(source, path), file);
    }
    return { repositoryRoot, clean };
  } catch (error) {
    await clean();
    throw error;
  }
}
