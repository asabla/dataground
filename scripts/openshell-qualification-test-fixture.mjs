import { copyFile, cp, mkdir, mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, resolve } from "node:path";
import { candidatePath } from "./openshell-credential-candidate.mjs";

const source = resolve(import.meta.dirname, "..");
const deployPath = "deploy/openshell";
export async function qualificationFixture(version = "0.1.12") {
  const manifest = candidatePath(version);
  const snapshotPath = `${deployPath}/credential-evidence/${version}-inputs`;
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
      manifest,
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
