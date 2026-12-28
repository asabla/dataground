# Deterministic scenarios

Use the smallest fixture that exercises the boundary under test. The [contract
fixtures](../../contracts/fixtures/manifest.json) are canonical JSON examples
for schema and decoder checks. Workbench builders in
[events](../../apps/workbench/src/events/fixtures.ts) and
[questions](../../apps/workbench/src/questions/fixtures.ts) create fresh typed
values with fixed identities and timestamps. Supply the test clock explicitly
when testing expiry. Keep malformed values local to the test that explains why
they are exceptional.

Adapter tests use the [runtime contract suite](../../internal/runtime/runtimetest/suite.go)
with a protocol fixture owned by each adapter. The reference runtime's
[scenario registry](../../internal/reference/runtime.go) produces independent
event journals. The [demo seed command](../../cmd/dataground-demo-seed/main.go)
creates workspace, service, route and invocation data through the public
loopback API. Run it against a disposable development scope as described in
[the reference runtime guide](reference-runtime.md).

| Scenario | Executable evidence |
| --- | --- |
| Invocation success, failure and cancellation | `TestAllReferenceRuntimeOutcomesReachTheAPI` runs the registered reference outcomes through the HTTP API. |
| Alias withdrawal across a page boundary | `TestAliasListingContinuesAfterWithdrawalAndExcludesOtherServices` checks a cursor after its anchor is withdrawn. |
| Event continuation and retry | `EventTimelineWorkflow.browser.test.tsx` controls completion of each page, retries the confirmed cursor, and changes identity while a read is pending. |
| Approval and question decisions | The adapter contract suite releases recorded responses after the turn starts. `QuestionWorkflow.browser.test.tsx` covers exact answer retry and advances the fixture clock to the expiry boundary. |
| Duplicate and out-of-order observations | `TestNormalizeDeduplicatesAndReorders` uses the reference journals. The workbench replay parser separately requires the server's returned stream to be contiguous. |
| Partial write and rollback | `TestRuntimeUsageIsAtomicScopedReplayableAndSourceOrdered` uses disposable PostgreSQL and checks that a failed write leaves its source sequence available for retry. |
| Seed and replay | `TestSeedReferenceAPIReplaysAndIsolatesDemoData` exercises the loopback seed twice in one scope and once in another. |

Allocate each fake transport and its recorded calls inside the scenario. Resolve
deferred responses in the order the scenario describes, including after a
refresh or identity change, so the test controls delivery independently of
request order.

The `runtime-checks` CI job runs both lifecycle packages, the reference runtime,
reconciliation and Codex adapter with the race detector. Its bounded fuzz runs
check repeated and reordered synthetic journal delivery and retain the existing
patch round trip. The reconciler checks the exact deadline boundary using a
fixed clock.

[Go coverage evidence](go-coverage.md) reports statement coverage and skipped tests for the focused CI suite.

The catalog establishes repeatable behavior for synthetic data. Provisioned
database conformance and accepted live runtime qualification have their own
[verification and release gates](../implementation/verification-and-release-gates.md).
