import { readFile } from "node:fs/promises";
import { resolve } from "node:path";

export async function checkPostgresTopology(root, compose, fail) {
  const primaryInit = await readFile(
    resolve(root, "deploy/storage/postgres-primary-init.sh"),
    "utf8",
  );
  const standbyEntrypoint = await readFile(
    resolve(root, "deploy/storage/postgres-standby-entrypoint.sh"),
    "utf8",
  );
  const primaryEntrypoint = await readFile(
    resolve(root, "deploy/storage/postgres-primary-entrypoint.sh"),
    "utf8",
  );
  const fenceScript = await readFile(resolve(root, "deploy/storage/postgres-fence.sh"), "utf8");
  const rejoinScript = await readFile(resolve(root, "deploy/storage/postgres-rejoin.sh"), "utf8");
  const routeProxy = await readFile(
    resolve(root, "internal/execution/recoveryconformance/pgrouteproxy/proxy.go"),
    "utf8",
  );
  const routeState = await readFile(
    resolve(root, "internal/execution/recoveryconformance/pgrouteproxy/route_state.go"),
    "utf8",
  );
  const routeCommand = await readFile(
    resolve(root, "cmd/dataground-postgres-route-conformance/main.go"),
    "utf8",
  );
  const routeSupervisor = await readFile(
    resolve(root, "cmd/dataground-postgres-route-conformance/supervisor.go"),
    "utf8",
  );
  const routeManager = await readFile(
    resolve(root, "cmd/dataground-postgres-route-conformance/manager.go"),
    "utf8",
  );
  const routeChildOwnership = await readFile(
    resolve(root, "cmd/dataground-postgres-route-conformance/child_ownership.go"),
    "utf8",
  );
  const routeChildOwnershipLinux = await readFile(
    resolve(root, "cmd/dataground-postgres-route-conformance/child_ownership_linux.go"),
    "utf8",
  );
  const routeOwnershipLinux = await readFile(
    resolve(root, "cmd/dataground-postgres-route-conformance/supervisor_ownership_linux.go"),
    "utf8",
  );
  const poolCommand = await readFile(
    resolve(root, "cmd/dataground-postgres-route-conformance/pool.go"),
    "utf8",
  );
  if (
    !compose.includes("image: postgres:18.4-bookworm") ||
    !compose.includes('user: "999:999"') ||
    !compose.includes('"127.0.0.1:55432:5432"') ||
    !compose.includes("PGDATA: /var/lib/postgresql/data/pgdata") ||
    !compose.includes("postgres-conformance-data:/var/lib/postgresql") ||
    !compose.includes("\n  postgres-conformance-data:")
  ) {
    fail("the disposable PostgreSQL recovery dependency is not isolated consistently");
  }
  const postgresCompose =
    compose.split("\n  postgres:")[1]?.split("\n  postgres-standby:")[0] ?? "";
  if (
    !postgresCompose.includes("mem_limit: 512m") ||
    !postgresCompose.includes("pids_limit: 256") ||
    !postgresCompose.includes("cap_drop:\n      - ALL") ||
    !postgresCompose.includes("no-new-privileges:true") ||
    !postgresCompose.includes("DATAGROUND_FENCE_PATH: /var/lib/postgresql/.dataground-fenced") ||
    !postgresCompose.includes("DATAGROUND_HEALTH_PASSWORD: dataground-health") ||
    !postgresCompose.includes("PGPASSFILE: /var/lib/postgresql/.dataground-replication-pass") ||
    !postgresCompose.includes("postgres-primary-entrypoint.sh") ||
    !postgresCompose.includes("wal_level=replica") ||
    !postgresCompose.includes("max_wal_senders=4") ||
    !postgresCompose.includes("max_replication_slots=4") ||
    !postgresCompose.includes("wal_keep_size=64MB") ||
    !postgresCompose.includes("wal_log_hints=on") ||
    postgresCompose.includes("cap_add:")
  ) {
    fail("the disposable PostgreSQL process does not retain its least-privilege boundary");
  }
  const standbyCompose =
    compose.split("\n  postgres-standby:")[1]?.split("\n  postgres-fence:")[0] ?? "";
  if (
    !standbyCompose.includes("postgres-failover") ||
    !standbyCompose.includes("image: postgres:18.4-bookworm") ||
    !standbyCompose.includes('user: "999:999"') ||
    !standbyCompose.includes('"127.0.0.1:55433:5432"') ||
    !standbyCompose.includes("postgres-standby-conformance-data:/var/lib/postgresql") ||
    !standbyCompose.includes("postgres-standby-entrypoint.sh") ||
    !standbyCompose.includes("mem_limit: 512m") ||
    !standbyCompose.includes("pids_limit: 256") ||
    !standbyCompose.includes("cap_drop:\n      - ALL") ||
    !standbyCompose.includes("no-new-privileges:true") ||
    standbyCompose.includes("cap_add:") ||
    !compose.includes("\n  postgres-standby-conformance-data:")
  ) {
    fail("the disposable PostgreSQL standby is not isolated consistently");
  }
  const fenceCompose =
    compose.split("\n  postgres-fence:")[1]?.split("\n  postgres-rejoin:")[0] ?? "";
  const rejoinCompose = compose.split("\n  postgres-rejoin:")[1]?.split("\nvolumes:")[0] ?? "";
  for (const [name, service, script] of [
    ["fence", fenceCompose, "postgres-fence.sh"],
    ["rejoin", rejoinCompose, "postgres-rejoin.sh"],
  ]) {
    if (
      !service.includes("postgres-failover-admin") ||
      !service.includes("image: postgres:18.4-bookworm") ||
      !service.includes('user: "999:999"') ||
      !service.includes("postgres-conformance-data:/var/lib/postgresql") ||
      !service.includes("DATAGROUND_FENCE_PATH: /var/lib/postgresql/.dataground-fenced") ||
      !service.includes(script) ||
      !service.includes("cap_drop:\n      - ALL") ||
      !service.includes("no-new-privileges:true") ||
      service.includes("ports:") ||
      service.includes("cap_add:")
    ) {
      fail(`the disposable PostgreSQL ${name} service is not isolated consistently`);
    }
  }
  if (
    !rejoinCompose.includes(
      "DATAGROUND_REPLICATION_PASSFILE: /var/lib/postgresql/.dataground-replication-pass",
    )
  ) {
    fail(
      "the PostgreSQL rejoin service does not retain its private replication credential boundary",
    );
  }
  if (
    !primaryInit.includes("host replication all all scram-sha-256") ||
    !primaryInit.includes('ALTER ROLE :"replication_role" WITH REPLICATION;') ||
    !primaryInit.includes('CREATE ROLE :"health_role" WITH LOGIN PASSWORD') ||
    !primaryInit.includes("NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION") ||
    !primaryInit.includes('REVOKE CONNECT, TEMPORARY ON DATABASE :"database" FROM PUBLIC;') ||
    !primaryInit.includes('GRANT CONNECT ON DATABASE :"database" TO :"health_role";') ||
    !primaryInit.includes('ALTER ROLE :"health_role" SET search_path = pg_catalog;') ||
    !primaryInit.includes("ALTER ROLE :\"health_role\" SET statement_timeout = '2s';") ||
    !standbyEntrypoint.includes("pg_basebackup") ||
    !standbyEntrypoint.includes("--write-recovery-conf") ||
    !standbyEntrypoint.includes("application_name=dataground-standby") ||
    !standbyEntrypoint.includes('exec postgres -D "$PGDATA"') ||
    !standbyEntrypoint.includes("-c hot_standby=on") ||
    !standbyEntrypoint.includes("-c wal_level=replica") ||
    !standbyEntrypoint.includes("-c max_wal_senders=4") ||
    !standbyEntrypoint.includes("-c max_replication_slots=4") ||
    !standbyEntrypoint.includes("-c wal_keep_size=64MB") ||
    !standbyEntrypoint.includes("-c wal_log_hints=on")
  ) {
    fail("the physical-streaming bootstrap has drifted from the failover contract");
  }
  const rewindIndex = rejoinScript.indexOf("pg_rewind");
  const standbySignalIndex = rejoinScript.indexOf('test -f "$PGDATA/standby.signal"');
  const passfileIndex = rejoinScript.indexOf('>"$DATAGROUND_REPLICATION_PASSFILE"');
  const primaryConnectionIndex = rejoinScript.indexOf("primary_conninfo = 'host=postgres-standby");
  const fenceRemovalIndex = rejoinScript.indexOf('rm -f "$fence"');
  if (
    !primaryEntrypoint.includes('if [ -e "$DATAGROUND_FENCE_PATH" ]') ||
    !primaryEntrypoint.includes("exit 78") ||
    !primaryEntrypoint.includes('exec /usr/local/bin/docker-entrypoint.sh "$@"') ||
    !fenceScript.includes("pg_isready --host postgres") ||
    !fenceScript.includes('>"$DATAGROUND_FENCE_PATH"') ||
    !rejoinScript.includes('if [ ! -f "$fence" ]') ||
    !rejoinScript.includes("pg_isready --host postgres") ||
    !rejoinScript.includes("SELECT NOT pg_is_in_recovery()") ||
    !rejoinScript.includes("--source-server=") ||
    !rejoinScript.includes("--write-recovery-conf") ||
    !rejoinScript.includes("--no-ensure-shutdown") ||
    !rejoinScript.includes("DATAGROUND_REPLICATION_PASSFILE") ||
    !rejoinScript.includes("postgres-standby:5432:*:%s:%s") ||
    !rejoinScript.includes("umask 077") ||
    !rejoinScript.includes("primary_conninfo = 'host=postgres-standby") ||
    !rejoinScript.includes("passfile=%s") ||
    rejoinScript.includes("password=") ||
    rewindIndex < 0 ||
    standbySignalIndex <= rewindIndex ||
    passfileIndex <= standbySignalIndex ||
    primaryConnectionIndex <= passfileIndex ||
    fenceRemovalIndex <= primaryConnectionIndex
  ) {
    fail("the explicit stale-primary fence and rejoin procedure has drifted");
  }
  if (
    !routeProxy.includes('net.ListenTCP("tcp4"') ||
    !routeProxy.includes('net.ListenUnix("unix"') ||
    !routeProxy.includes("os.Chmod(config.ControlSocket, 0o600)") ||
    !routeProxy.includes('Primary  Route = "primary"') ||
    !routeProxy.includes('Promoted Route = "promoted"') ||
    !routeProxy.includes("maxActiveConnections   = 64") ||
    !routeProxy.includes("maxControlConnections  = 8") ||
    !routeProxy.includes("selectionTimeout       = 7 * time.Second") ||
    !routeProxy.includes("probeRoundTimeout      = 2 * time.Second") ||
    !routeProxy.includes("confirmationInterval   = 200 * time.Millisecond") ||
    !routeProxy.includes("confirmationCount      = 3") ||
    !routeProxy.includes("proxy.generation++") ||
    !routeProxy.includes("connection.close()") ||
    !routeProxy.includes('"select "+strconv.FormatUint(expectedGeneration, 10)+"\\n"') ||
    !routeProxy.includes("proxy.selectWritable(expectedGeneration)") ||
    !routeProxy.includes("probeWritableRound(probeContext, routes, probe, expectedGeneration)") ||
    !routeProxy.includes("candidate.health.PromotionGeneration != expectedGeneration") ||
    !routeProxy.includes(
      "proxy.persistSelection(selected, expectedGeneration, controlGeneration)",
    ) ||
    !routeProxy.includes("proxy.state.write(state, true)") ||
    !routeProxy.includes("promotionGeneration <= proxy.promotionGeneration") ||
    !routeProxy.includes("prepareControlSocket(config.ControlSocket)") ||
    !routeProxy.includes("confirm recovered PostgreSQL route state") ||
    !routeProxy.includes("found multiple writable targets") ||
    !routeProxy.includes("found no writable target") ||
    !routeState.includes("routeStateVersion  = 1") ||
    !routeState.includes("maxRouteStateBytes = 512") ||
    !routeState.includes("directoryInfo.Mode().Perm() != 0o700") ||
    !routeState.includes("validPrivateRouteFile") ||
    !routeState.includes("temporary.Sync()") ||
    !routeState.includes("os.Rename(temporaryPath, store.path)") ||
    !routeState.includes("directoryFile.Sync()") ||
    !routeProxy.includes('host != "127.0.0.1"') ||
    !routeCommand.includes('case "serve":') ||
    !routeCommand.includes('case "supervise":') ||
    routeCommand.includes('case "route":') ||
    !routeCommand.includes('case "select":') ||
    !routeCommand.includes('case "status":') ||
    !routeCommand.includes('case "state":') ||
    !routeCommand.includes('case "role":') ||
    !routeCommand.includes('case "pool":') ||
    !routeCommand.includes('os.Getenv("DATAGROUND_TEST_DATABASE_URL")') ||
    !routeCommand.includes('os.Getenv("DATAGROUND_ROUTER_HEALTH_DATABASE_URL")') ||
    !routeCommand.includes("candidate.Host = target") ||
    !routeCommand.includes('flags.String("state-file"') ||
    !routeCommand.includes('flags.Uint64("promotion-generation"') ||
    !routeCommand.includes("pg_split_walfile_name(pg_walfile_name(pg_current_wal_lsn()))") ||
    !poolCommand.includes("poolConformanceSize       = int32(3)") ||
    !poolCommand.includes("poolOperationTimeout      = 2 * time.Second") ||
    !poolCommand.includes("poolPhaseTimeout          = 45 * time.Second") ||
    !poolCommand.includes("poolRetryInterval         = 200 * time.Millisecond") ||
    !poolCommand.includes('"pool-primary-ready"') ||
    !poolCommand.includes('"pool-failure-observed"') ||
    !poolCommand.includes('"pool-promoted-ready"') ||
    !poolCommand.includes("config.MinConns = poolConformanceSize") ||
    !poolCommand.includes("config.MaxConns = poolConformanceSize") ||
    !poolCommand.includes("pgxpool.NewWithConfig(ctx, config)") ||
    !poolCommand.includes("current.postmasterStarted.Equal(initial.postmasterStarted)") ||
    !poolCommand.includes("verifyPoolWrite(ctx, connection)") ||
    !poolCommand.includes("transaction.Rollback(ctx)") ||
    routeCommand.includes("password") ||
    poolCommand.includes("password")
  ) {
    fail("the stable PostgreSQL client endpoint has drifted from its bounded routing contract");
  }
  if (
    !routeSupervisor.includes(
      "RestartBackoffs:  []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}",
    ) ||
    !routeSupervisor.includes("ReadinessTimeout: 12 * time.Second") ||
    !routeSupervisor.includes("ShutdownTimeout:  3 * time.Second") ||
    !routeSupervisor.includes("command := exec.Command(executable, arguments...)") ||
    !routeSupervisor.includes("command.Stdout = io.Discard") ||
    !routeSupervisor.includes("command.Stderr = io.Discard") ||
    !routeSupervisor.includes("configureRouteChildOwnership(command)") ||
    !routeSupervisor.includes("acquireRouteSupervisorOwnership(config)") ||
    !routeSupervisor.includes("ownership.Close()") ||
    !routeSupervisor.includes("dependencies.StateStatus") ||
    !routeSupervisor.includes("routeChildArguments(config, initializing, os.Getpid())") ||
    !routeSupervisor.includes('"--mode", "serve"') ||
    !routeSupervisor.includes('"--supervisor-pid", strconv.Itoa(supervisorPID)') ||
    !routeSupervisor.includes("if initializing == stateExists") ||
    !routeSupervisor.includes("if attempt >= len(policy.RestartBackoffs)") ||
    !routeSupervisor.includes("stopRouteChild(child, childExit, policy.ShutdownTimeout)") ||
    !routeSupervisor.includes('const routerReadyState = "router-ready"') ||
    !routeSupervisor.includes('const routerRestartScheduledState = "router-restart-scheduled"') ||
    routeSupervisor.includes("password")
  ) {
    fail("the PostgreSQL route supervisor has drifted from its bounded conformance contract");
  }
  if (
    !routeManager.includes(
      "RestartBackoffs:  []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}",
    ) ||
    !routeManager.includes("ReadinessTimeout: 12 * time.Second") ||
    !routeManager.includes("ShutdownTimeout:  5 * time.Second") ||
    !routeManager.includes("acquireRouteManagerOwnership(config)") ||
    !routeManager.includes('errors.New("release PostgreSQL route manager ownership")') ||
    !routeManager.includes("command := exec.Command(executable, arguments...)") ||
    !routeManager.includes("command.Stdout = io.Discard") ||
    !routeManager.includes("command.Stderr = io.Discard") ||
    !routeManager.includes("configureRouteChildOwnership(command)") ||
    !routeManager.includes("runBoundedConformanceSupervisor(") ||
    !routeManager.includes("supervisorChildArguments(config, initializing, os.Getpid())") ||
    !routeManager.includes('"--mode", "supervise"') ||
    !routeManager.includes('"--manager-pid", strconv.Itoa(managerPID)') ||
    !routeManager.includes('const supervisorReadyState = "supervisor-ready"') ||
    !routeManager.includes(
      'const supervisorRestartScheduledState = "supervisor-restart-scheduled"',
    ) ||
    routeManager.includes("password")
  ) {
    fail("the PostgreSQL route manager has drifted from its bounded replacement contract");
  }
  if (
    !routeOwnershipLinux.includes("syscall.O_NOFOLLOW") ||
    !routeOwnershipLinux.includes("syscall.O_CLOEXEC") ||
    !routeOwnershipLinux.includes("syscall.LOCK_EX|syscall.LOCK_NB") ||
    !routeOwnershipLinux.includes('routeManagerOwnershipSuffix = ".manager.lock"') ||
    !routeOwnershipLinux.includes("acquireRouteManagerOwnership(") ||
    !routeOwnershipLinux.includes("routeManagerOwnershipPath(config.StateFile)") ||
    !routeOwnershipLinux.includes("info.Mode().Perm() != 0o600") ||
    !routeOwnershipLinux.includes("stat.Nlink != 1") ||
    !routeOwnershipLinux.includes("stat.Uid != uint32(os.Geteuid())")
  ) {
    fail("the PostgreSQL route ownership boundaries have drifted");
  }
  if (
    !routeCommand.includes('flags.Int("supervisor-pid"') ||
    !routeCommand.includes('flags.Int("manager-pid"') ||
    !routeCommand.includes("validateRouteChildOwnership(*supervisorPID)") ||
    !routeCommand.includes("validateRouteChildOwnership(*managerPID)") ||
    !routeChildOwnership.includes("os.Getppid() != expectedSupervisorPID") ||
    !routeChildOwnershipLinux.includes("Pdeathsig: syscall.SIGKILL")
  ) {
    fail("the PostgreSQL route child has drifted from its supervisor ownership contract");
  }
}
