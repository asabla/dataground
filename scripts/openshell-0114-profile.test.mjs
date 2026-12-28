import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { checkReleaseProfile } from "./openshell-profile/release-0114.mjs";

test("the checked 0.1.14 profile binds the exact qualification and supervisor bytes", () => {
  const { profile } = checkReleaseProfile();
  assert.equal(profile.openShellVersion, "0.1.14");
  assert.equal(profile.platform, "linux/amd64");
  for (const changed of [
    "runtime-0114-profile.json",
    "credential-evidence/0.1.14-qualification/gateway.toml",
    "runtime-conformance/0.1.14/supervisor-index.json",
    "runtime-conformance/0.1.14/supervisor-amd64.json",
  ]) {
    // Whitespace preserves parsed data but changes the reviewed byte commitment.
    const read = (file) => {
      const bytes = readFileSync(new URL(`../deploy/openshell/${file}`, import.meta.url));
      return file === changed ? Buffer.concat([bytes, Buffer.from("\n")]) : bytes;
    };
    assert.throws(
      () => checkReleaseProfile(read),
      /release inputs changed|supervisor index/,
      changed,
    );
  }
});
