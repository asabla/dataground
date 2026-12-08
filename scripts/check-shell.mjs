import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

const root = resolve(import.meta.dirname, "..");
const release = JSON.parse(
  readFileSync(resolve(import.meta.dirname, "shellcheck-release.json"), "utf8"),
);
const version = spawnSync("shellcheck", ["--version"], { encoding: "utf8", cwd: root });
if (
  version.error ||
  version.status !== 0 ||
  !version.stdout.split(/\r?\n/u).includes(`version: ${release.version}`)
) {
  console.error(
    `ShellCheck ${release.version} is required; install the pinned release before running this check.`,
  );
  process.exit(1);
}

const listed = spawnSync("git", ["ls-files", "-z", "--", "*.sh"], { encoding: "utf8", cwd: root });
if (listed.error || listed.status !== 0) {
  console.error("Could not list the checked-in shell scripts.");
  process.exit(1);
}
const scripts = listed.stdout.split("\0").filter(Boolean);
if (scripts.length === 0) {
  console.error("No checked-in shell scripts were found.");
  process.exit(1);
}

const result = spawnSync("shellcheck", ["--", ...scripts], { cwd: root, stdio: "inherit" });
if (result.error || result.status !== 0) {
  process.exitCode = result.status ?? 1;
} else {
  console.log(`ShellCheck ${release.version} passed for ${scripts.length} checked-in scripts.`);
}
