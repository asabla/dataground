import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

export function checkRecoveryContractV1(profile, fail) {
  const recoveryPhases = {
    prepare: ["fresh-scope", "fixture-provisioned", "object-retained-after-database-loss"],
    outage: ["finalization-fails-closed-during-object-outage", "catalog-remains-unbound"],
    recover: [
      "retained-object-present",
      "concurrent-catalog-adoption-after-restarts",
      "read-only-replay",
      "single-audit-commit",
    ],
    "committed-recover": [
      "catalog-commit-survived-process-loss",
      "object-consistent-after-process-loss",
      "read-only-replay-after-ambiguous-commit",
      "single-audit-after-ambiguous-commit",
    ],
    "commit-connection-loss": ["commit-connection-loss-preconditions", "commit-result-ambiguous"],
    "connection-loss-recover": [
      "catalog-commit-observed-after-connection-loss",
      "object-consistent-after-connection-loss",
      "read-only-replay-after-connection-loss",
      "single-audit-after-connection-loss",
    ],
    "pre-commit-connection-loss": [
      "pre-commit-connection-loss-preconditions",
      "pre-commit-result-ambiguous",
    ],
    "rolled-back-recover": [
      "rollback-observed-after-pre-commit-loss",
      "retained-object-adopted-after-rollback",
      "read-only-replay-after-rollback",
      "single-audit-after-rollback-adoption",
    ],
    "failover-recover": [
      "promoted-standby-has-replicated-fixture",
      "retained-object-unbound-after-primary-loss",
      "catalog-adopted-on-promoted-standby",
      "read-only-replay-after-failover",
      "single-audit-after-failover",
    ],
    "failover-commit-loss": [
      "in-flight-failover-preconditions",
      "primary-loss-during-commit-is-ambiguous",
    ],
    "failover-commit-recover": [
      "promoted-standby-ready-after-in-flight-loss",
      "atomic-catalog-outcome-observed-after-failover",
      "catalog-converged-after-in-flight-failover",
      "read-only-replay-after-in-flight-failover",
      "single-audit-after-in-flight-failover",
    ],
    "failover-rejoin-observe": [
      "rewound-primary-rejoined-read-only",
      "rejoined-standby-has-converged-catalog",
      "read-only-replay-on-rejoined-standby",
      "single-audit-on-rejoined-standby",
    ],
  };
  if (
    profile.recoveryConformance?.reportSchema !==
      "dataground.enforcement-recovery-conformance/v1" ||
    profile.recoveryConformance?.database !== "PostgreSQL 18.4 disposable test dependency" ||
    profile.recoveryConformance?.freshRunnerProcesses !== true ||
    profile.recoveryConformance?.postgresServerRestart !== true ||
    profile.recoveryConformance?.objectBackendOutage !== true ||
    profile.recoveryConformance?.objectContainerRecreated !== true ||
    profile.recoveryConformance?.concurrentRecoveryWorkers !== 8 ||
    profile.recoveryConformance?.clusteredFailover?.phase !== "failover-recover" ||
    profile.recoveryConformance?.clusteredFailover?.mode !==
      "PostgreSQL physical streaming replication" ||
    profile.recoveryConformance?.clusteredFailover?.nodes !== 2 ||
    profile.recoveryConformance?.clusteredFailover?.replicationBoundary !==
      "standby replay at or beyond captured primary WAL position" ||
    profile.recoveryConformance?.clusteredFailover?.promotionParameterSymmetry !==
      "identical WAL sender, slot, retention and hint settings" ||
    profile.recoveryConformance?.clusteredFailover?.primaryLoss !==
      "primary container stopped before promotion" ||
    profile.recoveryConformance?.clusteredFailover?.promotion !== "explicit pg_ctl promotion" ||
    profile.recoveryConformance?.clusteredFailover?.automaticElection !== false ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.address !==
      "127.0.0.1:55431" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.clientContract !==
      "unchanged database URL before and after promotion" ||
    JSON.stringify(
      profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.targets,
    ) !== JSON.stringify(["127.0.0.1:55432", "127.0.0.1:55433"]) ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.control !==
      "mode-0600 Unix socket in an exclusive mode-0700 private state workspace" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.routeChange !==
      "durably persisted control-triggered generation-bound health confirmation after external promotion" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.existingSessions !==
      "closed on route change without transaction replay" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection?.probe !==
      "PostgreSQL recovery, transaction read-only state and WAL timeline through a non-owner identity without application table privileges" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.targets !== "both startup-predeclared loopback endpoints probed concurrently" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.acceptance !==
      "three consecutive observations of one writable primary on the expected PostgreSQL timeline" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.confirmations !== 3 ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.confirmationIntervalMillis !== 200 ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.generationBinding !== "caller-supplied exact PostgreSQL timeline ID" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.staleGeneration !== "rejected without route or session change" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.concurrentRouteChange !== "invalidates in-progress confirmation" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.zeroWritable !== "rejected without route or session change" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.multipleWritable !== "rejected without route or session change" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.healthSelection
      ?.promotionOwnership !== "external" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.restartRecovery?.state !==
      "canonical mode-0600 cluster-scoped record binding route, PostgreSQL timeline and both predeclared targets" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.restartRecovery?.lock !==
      "exclusive non-blocking advisory lock held for the router process lifetime" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.restartRecovery
      ?.updateOrder !==
      "temporary file sync, atomic replacement and parent-directory sync before route or session change" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.restartRecovery
      ?.startupAcceptance !==
      "three consecutive unique-writable observations matching the exact persisted route and PostgreSQL timeline before traffic acceptance" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.restartRecovery
      ?.staleControlSocket !==
      "single-link current-user-owned mode-0600 socket reclaimed only while the state lock is held" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.restartRecovery
      ?.processLoss !==
      "SIGKILL after promoted state persistence followed by recovery without caller-supplied route or timeline" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.restartRecovery
      ?.clusterReset !==
      "persisted state retired only after the disposable database cluster and router are stopped" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.implementation !== "same-binary conformance parent with one router child" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.readiness !==
      "private state control succeeds after exact persisted route and PostgreSQL timeline reconfirmation" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.restartBudget !== 3 ||
    JSON.stringify(
      profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
        ?.restartBackoffSeconds,
    ) !== JSON.stringify([2, 4, 8]) ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.processLoss !== "SIGKILL child while the parent remains active" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.preReadyTraffic !==
      "stable endpoint unavailable until the replacement child reports readiness" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.childOwnership !==
      "Linux parent-death SIGKILL plus expected supervisor PID recheck before socket creation" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.parentLoss !==
      "SIGKILL supervisor terminates the owned child and makes readiness and traffic unavailable" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.parentReplacement !==
      "recovery-only replacement reconfirms the exact persisted route and PostgreSQL timeline before readiness" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.singletonOwnership !==
      "exclusive non-blocking supervisor-lifetime lock in the private route workspace" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.contender !==
      "rejected before state inspection or child launch without disturbing the active owner" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.controlledTakeover !==
      "recovery-only replacement acquires released ownership after the former supervisor and child terminate" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.exhaustion !== "supervisor exits nonzero without serving traffic" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.implementation !==
      "same-binary outer conformance parent with one singleton supervisor child" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.readiness !==
      "private state control succeeds only after the managed supervisor restores the exact persisted route and PostgreSQL timeline" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.restartBudget !== 3 ||
    JSON.stringify(
      profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
        ?.restartBackoffSeconds,
    ) !== JSON.stringify([2, 4, 8]) ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.supervisorLoss !== "SIGKILL supervisor and owned router while the manager remains active" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.preReadyTraffic !==
      "stable endpoint unavailable throughout bounded replacement backoff and recovery" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.childOwnership !==
      "Linux parent-death SIGKILL plus expected manager PID recheck before singleton acquisition" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.replacement !==
      "automatic recovery-only supervisor replacement reconfirms exact persisted state before readiness" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.parentLoss !==
      "SIGKILL manager terminates the owned supervisor and router before controlled manager replacement" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.singletonOwnership !==
      "exclusive non-blocking manager-lifetime lock in the private route workspace" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.contender !==
      "rejected before state inspection or supervisor launch without disturbing the active hierarchy" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.controlledTakeover !==
      "recovery-only replacement acquires released ownership after the former manager and descendants terminate" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.exhaustion !==
      "fourth consecutive supervisor loss exhausts the manager budget, terminates the hierarchy and leaves both service surfaces unavailable" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision?.manager
      ?.exhaustionRecovery !==
      "explicit recovery-only manager reacquires both ownership layers and reconfirms unchanged state before readiness" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.supervision
      ?.productionCertified !== false ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.longLivedPool
      ?.implementation !== "one pgxpool process across primary loss and route switch" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.longLivedPool
      ?.connections !== 3 ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.longLivedPool
      ?.outageObservation !== "at least one failed independent role probe before promotion" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.longLivedPool
      ?.reconnection !== "bounded retries through the unchanged URL" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.longLivedPool
      ?.operationTimeoutMillis !== 2000 ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.longLivedPool
      ?.phaseTimeoutSeconds !== 45 ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.longLivedPool
      ?.retryIntervalMillis !== 200 ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.longLivedPool
      ?.postSwitchAcceptance !==
      "three distinct promoted-primary sessions with rollback-scoped temporary writes" ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.longLivedPool
      ?.transactionReplay !== false ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.automaticDiscovery !==
      false ||
    profile.recoveryConformance?.clusteredFailover?.stableClientEndpoint?.productionCertified !==
      false ||
    profile.recoveryConformance?.clusteredFailover?.partitionFencing !== false ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.observePhase !==
      "failover-rejoin-observe" ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.fence !==
      "persistent data-volume marker enforced before PostgreSQL startup" ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.fenceMode !==
      "explicit after old primary is stopped" ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.staleStartExitCode !== 78 ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.rewind !==
      "pg_rewind from promoted primary before fence removal" ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.uncleanTarget !==
      "rejected; fresh rebuild required" ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.replicationCredential !==
      "mode-0600 private data-volume passfile" ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.primaryConnection !==
      "explicit promoted-service primary_conninfo with private passfile" ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.rejoinRole !==
      "read-only physical standby" ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.replicationBoundary !==
      "durable post-promotion binding and audit WAL flush position" ||
    profile.recoveryConformance?.clusteredFailover?.stalePrimaryRejoin?.automaticFencing !==
      false ||
    profile.recoveryConformance?.clusteredFailover?.inFlightCommit?.lossPhase !==
      "failover-commit-loss" ||
    profile.recoveryConformance?.clusteredFailover?.inFlightCommit?.recoveryPhase !==
      "failover-commit-recover" ||
    profile.recoveryConformance?.clusteredFailover?.inFlightCommit?.faultBoundary !==
      "COMMIT forwarded with response withheld before primary loss" ||
    JSON.stringify(
      profile.recoveryConformance?.clusteredFailover?.inFlightCommit?.acceptedOutcomes,
    ) !== JSON.stringify(["exact binding and audit", "no binding or audit"]) ||
    profile.recoveryConformance?.clusteredFailover?.inFlightCommit?.finalState !==
      "one exact binding and audit with read-only replay" ||
    profile.recoveryConformance?.ambiguousCatalogCommit?.processLoss?.phase !== "commit-loss" ||
    profile.recoveryConformance?.ambiguousCatalogCommit?.processLoss?.terminationBoundary !==
      "after PostgreSQL commit before finalizer acknowledgement" ||
    profile.recoveryConformance?.ambiguousCatalogCommit?.processLoss?.expectedExitCode !== 86 ||
    profile.recoveryConformance?.ambiguousCatalogCommit?.connectionLoss?.phase !==
      "commit-connection-loss" ||
    profile.recoveryConformance?.ambiguousCatalogCommit?.connectionLoss?.faultBoundary !==
      "PostgreSQL COMMIT completion before client observation" ||
    profile.recoveryConformance?.ambiguousCatalogCommit?.connectionLoss?.transport !==
      "bounded loopback protocol proxy" ||
    profile.recoveryConformance?.ambiguousCatalogCommit?.preDurabilityConnectionLoss?.phase !==
      "pre-commit-connection-loss" ||
    profile.recoveryConformance?.ambiguousCatalogCommit?.preDurabilityConnectionLoss
      ?.faultBoundary !== "PostgreSQL COMMIT request before server observation" ||
    profile.recoveryConformance?.ambiguousCatalogCommit?.preDurabilityConnectionLoss
      ?.expectedOutcome !== "transaction rolled back" ||
    JSON.stringify(profile.recoveryConformance?.phases) !== JSON.stringify(recoveryPhases)
  ) {
    fail("the joint PostgreSQL and enforcement-object recovery contract is incomplete");
  }
}

export async function checkRecoveryImplementationV1(root, fail) {
  const recoverySuite = await readFile(
    resolve(root, "internal/execution/recoveryconformance/suite.go"),
    "utf8",
  );
  const commitLossSuite = await readFile(
    resolve(root, "internal/execution/recoveryconformance/commit_loss.go"),
    "utf8",
  );
  const connectionLossSuite = await readFile(
    resolve(root, "internal/execution/recoveryconformance/commit_connection_loss.go"),
    "utf8",
  );
  const preCommitConnectionLossSuite = await readFile(
    resolve(root, "internal/execution/recoveryconformance/pre_commit_connection_loss.go"),
    "utf8",
  );
  const failoverSuite = await readFile(
    resolve(root, "internal/execution/recoveryconformance/failover.go"),
    "utf8",
  );
  const failoverCommitSuite = await readFile(
    resolve(root, "internal/execution/recoveryconformance/failover_commit_loss.go"),
    "utf8",
  );
  const failoverRejoinSuite = await readFile(
    resolve(root, "internal/execution/recoveryconformance/failover_rejoin.go"),
    "utf8",
  );
  const commitProxy = await readFile(
    resolve(root, "internal/execution/recoveryconformance/pgcommitproxy/proxy.go"),
    "utf8",
  );
  const recoveryImplementation = `${recoverySuite}\n${commitLossSuite}\n${connectionLossSuite}\n${preCommitConnectionLossSuite}\n${failoverSuite}\n${failoverCommitSuite}\n${failoverRejoinSuite}`;
  const recoveryCommand = await readFile(
    resolve(root, "cmd/dataground-enforcement-recovery-conformance/main.go"),
    "utf8",
  );
  if (
    !recoveryImplementation.includes("const ConcurrentRecoveryWorkers = 8") ||
    !/PhaseOutage\s+Phase = "outage"/.test(recoveryImplementation) ||
    !/PhaseCommitLoss\s+Phase = "commit-loss"/.test(recoveryImplementation) ||
    !/PhaseCommittedRecover\s+Phase = "committed-recover"/.test(recoveryImplementation) ||
    !/PhaseCommitConnectionLoss\s+Phase = "commit-connection-loss"/.test(recoveryImplementation) ||
    !/PhaseConnectionLossRecover\s+Phase = "connection-loss-recover"/.test(
      recoveryImplementation,
    ) ||
    !/PhasePreCommitConnectionLoss\s+Phase = "pre-commit-connection-loss"/.test(
      recoveryImplementation,
    ) ||
    !/PhaseRolledBackRecover\s+Phase = "rolled-back-recover"/.test(recoveryImplementation) ||
    !/PhaseFailoverRecover\s+Phase = "failover-recover"/.test(recoveryImplementation) ||
    !/PhaseFailoverCommitLoss\s+Phase = "failover-commit-loss"/.test(recoveryImplementation) ||
    !/PhaseFailoverCommitRecover\s+Phase = "failover-commit-recover"/.test(
      recoveryImplementation,
    ) ||
    !/PhaseFailoverRejoinObserve\s+Phase = "failover-rejoin-observe"/.test(
      recoveryImplementation,
    ) ||
    !recoveryImplementation.includes('"finalization-fails-closed-during-object-outage"') ||
    !recoveryImplementation.includes('"concurrent-catalog-adoption-after-restarts"') ||
    !recoveryImplementation.includes('"read-only-replay-after-ambiguous-commit"') ||
    !recoveryImplementation.includes('"commit-result-ambiguous"') ||
    !recoveryImplementation.includes('"read-only-replay-after-connection-loss"') ||
    !recoveryImplementation.includes('"pre-commit-result-ambiguous"') ||
    !recoveryImplementation.includes('"retained-object-adopted-after-rollback"') ||
    !recoveryImplementation.includes('"read-only-replay-after-rollback"') ||
    !recoveryImplementation.includes('"promoted-standby-has-replicated-fixture"') ||
    !recoveryImplementation.includes('"catalog-adopted-on-promoted-standby"') ||
    !recoveryImplementation.includes('"read-only-replay-after-failover"') ||
    !recoveryImplementation.includes('"primary-loss-during-commit-is-ambiguous"') ||
    !recoveryImplementation.includes('"atomic-catalog-outcome-observed-after-failover"') ||
    !recoveryImplementation.includes('"catalog-converged-after-in-flight-failover"') ||
    !recoveryImplementation.includes('"read-only-replay-after-in-flight-failover"') ||
    !recoveryImplementation.includes('"rewound-primary-rejoined-read-only"') ||
    !recoveryImplementation.includes('"rejoined-standby-has-converged-catalog"') ||
    !recoveryImplementation.includes('"read-only-replay-on-rejoined-standby"') ||
    !recoveryImplementation.includes('"single-audit-on-rejoined-standby"') ||
    !recoveryImplementation.includes("newArrivalBarrier(ConcurrentRecoveryWorkers)")
  ) {
    fail("the executable recovery suite has drifted from the scored profile");
  }
  if (
    !commitProxy.includes('net.Listen("tcp", "127.0.0.1:0")') ||
    !commitProxy.includes("address.IsLoopback()") ||
    !commitProxy.includes("const maxMessageBytes = 16 << 20") ||
    !commitProxy.includes("proxy.listener.Close()") ||
    !commitProxy.includes('bytes.Equal(payload, []byte("COMMIT\\x00"))') ||
    !/BeforeCommitDurability\s+FaultPoint = "before-commit-durability"/.test(commitProxy) ||
    !/AfterCommitDurability\s+FaultPoint = "after-commit-durability"/.test(commitProxy) ||
    !/DuringCommitPrimaryLoss\s+FaultPoint = "during-commit-primary-loss"/.test(commitProxy) ||
    !commitProxy.includes("close(proxy.forwarded)") ||
    !commitProxy.includes("close(proxy.dropped)")
  ) {
    fail("the bounded loopback PostgreSQL commit proxy has drifted from the recovery contract");
  }
  if (
    !recoveryCommand.includes("const commitLossExitCode = 86") ||
    !recoveryCommand.includes("func() { os.Exit(commitLossExitCode) }") ||
    !recoveryCommand.includes("recoveryconformance.RunCommitLoss") ||
    !recoveryCommand.includes("recoveryconformance.RunCommittedRecover")
  ) {
    fail("the recovery command has drifted from the process-loss contract");
  }
  if (
    !recoveryCommand.includes("pgcommitproxy.Start") ||
    !recoveryCommand.includes("recoveryconformance.RunCommitConnectionLoss") ||
    !recoveryCommand.includes("recoveryconformance.RunConnectionLossRecover") ||
    !recoveryCommand.includes("recoveryconformance.RunPreCommitConnectionLoss") ||
    !recoveryCommand.includes("recoveryconformance.RunRolledBackRecover") ||
    !recoveryCommand.includes("pgcommitproxy.BeforeCommitDurability") ||
    !recoveryCommand.includes("pgcommitproxy.AfterCommitDurability") ||
    !recoveryCommand.includes("10*time.Second")
  ) {
    fail("the recovery command has drifted from the commit-connection-loss contract");
  }
  if (
    !recoveryCommand.includes("recoveryconformance.RunFailoverRecover") ||
    !recoveryCommand.includes("verifyPromotedFixture") ||
    !recoveryCommand.includes("pg_is_in_recovery()") ||
    !recoveryCommand.includes("current_setting('transaction_read_only')")
  ) {
    fail("the recovery command has drifted from the promoted-standby contract");
  }
  if (
    !recoveryCommand.includes("recoveryconformance.RunFailoverCommitLoss") ||
    !recoveryCommand.includes("recoveryconformance.RunFailoverCommitRecover") ||
    !recoveryCommand.includes("pgcommitproxy.DuringCommitPrimaryLoss") ||
    !recoveryCommand.includes('io.WriteString(signalFile, "commit-forwarded\\n")') ||
    !recoveryCommand.includes("validPrimaryLossSignalFD")
  ) {
    fail("the recovery command has drifted from the in-flight failover contract");
  }
  if (
    !recoveryCommand.includes("recoveryconformance.RunFailoverRejoinObserve") ||
    !recoveryCommand.includes("verifyRejoinedFixture") ||
    !recoveryCommand.includes("inRecovery != expectedRecovery") ||
    !recoveryCommand.includes("transactionReadOnly != expectedReadOnly")
  ) {
    fail("the recovery command has drifted from the stale-primary rejoin contract");
  }
}
