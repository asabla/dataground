"""Run an existing exact-source preparation suite on a disposable checkout.

Unlike the fast Python gate, these conformance tests require upstream source.
"""

import argparse
import json
import re
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CANDIDATES = {
    "codex": ("codex-compatibility", "https://github.com/openai/codex.git"),
    "supervisor": (
        "supervisor-compatibility",
        "https://github.com/NVIDIA/OpenShell.git",
    ),
}


def check_source_preparation(candidate: str) -> None:
    directory, repository = CANDIDATES[candidate]
    inputs = ROOT / "deploy" / "openshell" / directory
    profile = json.loads((inputs / "source.json").read_bytes())
    commit = profile["sourceCommit"]
    if (
        profile["sourceRepository"] != repository
        or not isinstance(commit, str)
        or re.fullmatch(r"[0-9a-f]{40}", commit) is None
    ):
        raise ValueError("source preparation requires the checked upstream coordinates")

    with tempfile.TemporaryDirectory(prefix="dg-source-preparation-") as temporary:
        checkout = Path(temporary) / "source"
        subprocess.run(["git", "init", "--quiet", str(checkout)], check=True)
        subprocess.run(
            ["git", "remote", "add", "origin", repository], cwd=checkout, check=True
        )
        subprocess.run(
            ["git", "fetch", "--depth=1", "origin", commit], cwd=checkout, check=True
        )
        subprocess.run(
            ["git", "checkout", "--quiet", "--detach", "FETCH_HEAD"],
            cwd=checkout,
            check=True,
        )
        observed = subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=checkout, text=True
        ).strip()
        if observed != commit:
            raise ValueError(
                "source preparation checkout does not match the checked commit"
            )
        subprocess.run(
            [sys.executable, str(inputs / "prepare-source_test.py"), str(checkout)],
            cwd=ROOT,
            check=True,
        )


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("candidate", choices=tuple(CANDIDATES))
    args = parser.parse_args()
    check_source_preparation(args.candidate)


if __name__ == "__main__":
    main()
