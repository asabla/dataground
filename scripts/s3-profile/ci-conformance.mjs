import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

export async function checkConformanceWorkflow(root, fail) {
  const workflow = await readFile(resolve(root, ".github/workflows/ci.yml"), "utf8");
  const storageWorkflow = workflow
    .split(/(?=^ {2}[a-z][a-z0-9-]*:)/m)
    .filter((job) => /^ {2}(s3-enforcement-conformance|postgres-failover-conformance):/.test(job))
    .join("\n");
  const packageManifest = JSON.parse(await readFile(resolve(root, "package.json"), "utf8"));
  if (
    !packageManifest.scripts?.verify?.includes("pnpm run s3:profile:check") ||
    !workflow.includes("pnpm verify") ||
    !workflow.includes("dataground-s3-conformance") ||
    !workflow.includes("dataground-enforcement-recovery-conformance") ||
    !workflow.includes("--phase outage") ||
    !workflow.includes("stop seaweedfs") ||
    !workflow.includes("rm --force seaweedfs") ||
    !workflow.includes("up --detach seaweedfs") ||
    !workflow.includes("restart postgres") ||
    !workflow.includes("--phase commit-loss") ||
    !workflow.includes('"$status" -ne 86') ||
    !workflow.includes("--phase committed-recover") ||
    !workflow.includes("--phase commit-connection-loss") ||
    !workflow.includes("--phase connection-loss-recover") ||
    !workflow.includes("--phase pre-commit-connection-loss") ||
    !workflow.includes("--phase rolled-back-recover") ||
    !workflow.includes("postgres-failover-conformance") ||
    !workflow.includes("--profile postgres-failover") ||
    !workflow.includes(
      "DATAGROUND_ROUTED_DATABASE_URL: postgres://dataground:dataground@127.0.0.1:55431/dataground_conformance?sslmode=disable",
    ) ||
    !workflow.includes(
      "DATAGROUND_ROUTER_HEALTH_DATABASE_URL: postgres://dataground_health:dataground-health@127.0.0.1:55431/dataground_conformance?sslmode=disable",
    ) ||
    workflow.includes("DATAGROUND_PRIMARY_DATABASE_URL") ||
    workflow.includes("DATAGROUND_PROMOTED_DATABASE_URL") ||
    !workflow.includes('go build -o "$router" ./cmd/dataground-postgres-route-conformance') ||
    !workflow.includes("--listen-address 127.0.0.1:55431") ||
    !workflow.includes("--primary-target 127.0.0.1:55432") ||
    !workflow.includes("--promoted-target 127.0.0.1:55433") ||
    !workflow.includes('--control-socket "$control"') ||
    !workflow.includes('--state-file "$state"') ||
    !workflow.includes('install -d -m 700 "$workspace"') ||
    !workflow.includes("--promotion-generation") ||
    !workflow.includes("postgres-primary-generation") ||
    !workflow.includes("postgres-promoted-generation") ||
    !workflow.includes("Reject concurrent route supervisor contender") ||
    !workflow.includes("concurrent route supervisor acquired active ownership") ||
    !workflow.includes("route supervisor contender disturbed the active ownership boundary") ||
    !workflow.includes("state.supervisor.lock") ||
    !workflow.includes("Reject concurrent route manager contender") ||
    !workflow.includes("route manager contender disturbed the active ownership boundary") ||
    !workflow.includes("state.manager.lock") ||
    !workflow.includes('timeout --signal=KILL 5s "$router"') ||
    !workflow.includes('"PostgreSQL route manager failed"') ||
    !workflow.includes("stable database endpoint accepted a stale promotion generation") ||
    !workflow.includes("stale promotion generation changed the stable database route") ||
    !workflow.includes(
      "stable database endpoint accepted a stale in-flight promotion generation",
    ) ||
    !workflow.includes("stale in-flight promotion generation changed the stable database route") ||
    !workflow.includes("promoted_generation <= initial_generation") ||
    !workflow.includes("stable database endpoint selected a target before promotion") ||
    !workflow.includes("failed health selection changed the stable database route") ||
    !workflow.includes('selected=$("$router" \\') ||
    !workflow.includes('--mode pool >"$pool_stdout" 2>"$pool_stderr"') ||
    !workflow.includes("'pool-primary-ready'") ||
    !workflow.includes("'pool-failure-observed'") ||
    !workflow.includes("'pool-promoted-ready'") ||
    !workflow.includes(
      "expected_pool_states=$'pool-primary-ready\\npool-failure-observed\\npool-promoted-ready'",
    ) ||
    !workflow.includes("long-lived database pool did not reconnect through the stable endpoint") ||
    !workflow.includes("Supervise stable endpoint after router process loss") ||
    !workflow.includes("--mode supervise") ||
    !workflow.includes("--mode manage") ||
    !workflow.includes('manager_pid=$(cat "$RUNNER_TEMP/postgres-route-manager.pid")') ||
    !workflow.includes('supervisor_pid=$(pgrep --parent "$manager_pid" || true)') ||
    !workflow.includes('child_pid=$(pgrep --parent "$supervisor_pid" || true)') ||
    !workflow.includes('kill -KILL "$child_pid"') ||
    !workflow.includes("route manager reported readiness before router recovery") ||
    !workflow.includes("stable database endpoint remained usable after router process loss") ||
    !workflow.includes("Automatically replace supervisor after process loss") ||
    !workflow.includes('kill -KILL "$supervisor_pid"') ||
    !workflow.includes(
      "expected_manager_states=$'supervisor-ready\\nsupervisor-restart-scheduled\\nsupervisor-ready'",
    ) ||
    !workflow.includes("supervisor process loss did not enter bounded replacement backoff") ||
    !workflow.includes("route manager reported readiness before supervisor replacement") ||
    !workflow.includes("route manager did not restore the exact persisted supervisor boundary") ||
    !workflow.includes("Replace manager after parent process loss") ||
    !workflow.includes('kill -KILL "$manager_pid"') ||
    !workflow.includes('rm --force "$RUNNER_TEMP/postgres-route-manager.pid"') ||
    !workflow.includes("managed route processes outlived the manager ownership boundary") ||
    !workflow.includes("manager process loss left route readiness available") ||
    !workflow.includes("manager process loss left the stable database endpoint available") ||
    !workflow.includes("replacement manager did not recover the exact ownership boundary") ||
    !workflow.includes("Exhaust route manager restart budget and recover") ||
    !workflow.includes(
      "expected_exhausted_states=$'supervisor-ready\\nsupervisor-restart-scheduled\\nsupervisor-ready\\nsupervisor-restart-scheduled\\nsupervisor-ready\\nsupervisor-restart-scheduled\\nsupervisor-ready'",
    ) ||
    !workflow.includes("route manager did not enter the expected restart backoff") ||
    !workflow.includes("exhausted route manager left a managed route process") ||
    !workflow.includes("exhausted route manager left route readiness available") ||
    !workflow.includes("exhausted route manager left the stable database endpoint available") ||
    !workflow.includes("exhausted route manager emitted unexpected lifecycle output") ||
    !workflow.includes("state_ownership_before=$(stat --format '%d:%i' \"$state.lock\")") ||
    !workflow.includes("postgres-route-manager-exhaustion-recovery.stdout") ||
    !workflow.includes("recovered manager did not restore the exact exhaustion boundary") ||
    !workflow.includes("replacement database endpoint manager emitted unexpected output") ||
    !workflow.includes("stable database endpoint did not recover its exact private state") ||
    !workflow.includes("stat --format '%a' \"$state.lock\"") ||
    !workflow.includes('rm "$state"') ||
    !workflow.includes("stable database endpoint remained usable before route change") ||
    !workflow.includes(
      "DATAGROUND_TEST_DATABASE_URL: $" + "{{ env.DATAGROUND_ROUTED_DATABASE_URL }}",
    ) ||
    !workflow.includes("pg_current_wal_lsn()") ||
    !workflow.includes("pg_last_wal_replay_lsn()") ||
    !workflow.includes("stop postgres") ||
    !workflow.includes("pg_ctl promote") ||
    !workflow.includes("--phase failover-recover") ||
    !workflow.includes("--phase failover-commit-loss") ||
    !workflow.includes("--primary-loss-signal-fd 3") ||
    !workflow.includes('state" != "commit-forwarded') ||
    !workflow.includes("--phase failover-commit-recover") ||
    !workflow.includes("--profile postgres-failover-admin run --rm --no-deps postgres-fence") ||
    !workflow.includes('"$exit_code" -ne 78') ||
    !workflow.includes("--profile postgres-failover-admin run --rm --no-deps postgres-rejoin") ||
    !workflow.includes("dataground_stale_write_probe") ||
    !workflow.includes("pg_current_wal_flush_lsn()") ||
    !workflow.includes("pg_stat_replication") ||
    !workflow.includes("rejoin check failed: target-state=") ||
    !workflow.includes("' boundary-replayed='") ||
    !workflow.includes("' replay-paused='") ||
    !workflow.includes("--phase failover-rejoin-observe") ||
    !workflow.includes("DATAGROUND_TEST_DATABASE_URL") ||
    !workflow.includes("deploy/storage/seaweedfs-conformance.yml up --detach") ||
    storageWorkflow.split("printf '%s' 'dataground-s3-ready'").length !== 3 ||
    storageWorkflow.split("--fail --max-time 2 --silent").length !== 5 ||
    storageWorkflow.split('--upload-file "$readiness_expected"').length !== 3 ||
    storageWorkflow.split('--output "$readiness_observed"').length !== 3 ||
    storageWorkflow.split('cmp --silent "$readiness_expected" "$readiness_observed"').length !==
      3 ||
    !workflow.includes("deploy/storage/seaweedfs-conformance.yml down --volumes")
  ) {
    fail("CI does not enforce the pinned live conformance profile");
  }
}
