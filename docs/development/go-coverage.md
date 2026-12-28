# Go coverage evidence

The [Go coverage job](../../.github/workflows/ci.yml) measures statement
coverage for the API, worker, domain, lifecycle, reconciliation, reference
runtime and selected adapter packages. It runs in parallel with repository
verification, race checks and provisioned conformance. The job summary lists
each measured package, its test outcome and every skipped test. The
`go-coverage` artifact contains the summary and Go coverage profile. Use
`go tool cover -html=coverage.out` from the checkout to review individual
statements.

The [baseline](../../scripts/go-coverage-baseline.json) records the first
focused Linux measurement with the pinned Go toolchain. The minimum for each
gated package is its initial measurement rounded down to a whole percent.
The job fails when a gated package is missing, unmeasured, unsuccessful or
below its minimum. These floors cover entry points and domain boundaries
where regressions in command startup, lifecycle and recovery matter. Review
the affected statements when coverage falls. If a reviewed change legitimately
moves code across a boundary, update the affected baseline with a fresh
measurement and explain the change in the PR.

The focused job uses in-process and fixture-driven tests. Its skip list reports
tests that declare missing dependencies, including PostgreSQL, installed native
binaries, or live governed fixture configuration. The repository verification
job provisions PostgreSQL, and separate conformance jobs exercise their
declared backends. Kernel process ownership has separate verification outside
the instrumented package list. Use the
[scenario catalog](scenario-catalog.md) to find behavior checks and the
[release gates](../implementation/verification-and-release-gates.md) to find
qualification requirements.
