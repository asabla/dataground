package codex_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Both nodes and their private sockets belong to this scenario. Never stop
// or promote a database identified by the caller's fixture URL.
type recoveryPostgres struct {
	primary, standby *recoveryNode
	docker           func(...string) string
}

type recoveryNode struct {
	id, socket string
	removed    bool
}

func startRecoveryPostgres(t *testing.T, ctx context.Context, docker func(...string) string, cleanup func(...string)) *recoveryPostgres {
	t.Helper()
	var secret [32]byte
	rand.Read(secret[:])
	password := hex.EncodeToString(secret[:])
	// Pass disposable credentials through the environment, never command arguments.
	t.Setenv("POSTGRES_PASSWORD", password)
	t.Setenv("PGPASSWORD", password)
	t.Setenv("DATAGROUND_TEST_CHECKPOINT_DATABASE_URL", "postgres://dataground:"+password+"@localhost/dg_checkpoint_fixture?host=/run/fixture-db&sslmode=disable")
	pair := &recoveryPostgres{docker: docker}
	create := func(source *recoveryNode) *recoveryNode {
		t.Helper()
		validID := regexp.MustCompile("^[a-f0-9]{64}$")
		node := &recoveryNode{socket: docker("volume", "create")}
		if !validID.MatchString(node.socket) {
			t.Fatal("unexpected database volume")
		}
		t.Cleanup(func() { cleanup("volume", "rm", node.socket) })
		args := []string{"create", "--network", "none", "--restart=no",
			"--mount", "type=volume,source=" + node.socket + ",target=/var/run/postgresql",
			"--env", "PGPASSWORD"}
		const image = "postgres:18.4-bookworm"
		if source == nil {
			args = append(args, "--env", "POSTGRES_PASSWORD", "--env", "POSTGRES_USER=dataground", "--env", "POSTGRES_DB=dg_checkpoint_fixture",
				"--env", "POSTGRES_INITDB_ARGS=--auth-local=scram-sha-256", image, "-c", "listen_addresses=")
		} else {
			args = append(args, "--user", "postgres", "--mount", "type=volume,source="+source.socket+",target=/run/primary-db,readonly",
				image, "sh", "-ec", `
                pg_basebackup -h /run/primary-db -U dataground -D "$PGDATA" -R --checkpoint=fast --no-password
                exec postgres -c listen_addresses=
            `)
		}
		node.id = docker(args...)
		if !validID.MatchString(node.id) {
			t.Fatal("unexpected database container")
		}
		t.Cleanup(func() {
			if !node.removed {
				cleanup("rm", "-fv", node.id)
			}
		})
		docker("start", node.id)
		return node
	}
	pair.primary = create(nil)
	pair.require(t, ctx, pair.primary, "primary startup", "SELECT NOT pg_is_in_recovery()")
	pair.standby = create(pair.primary)
	pair.require(t, ctx, pair.standby, "physical streaming", `SELECT pg_is_in_recovery() AND current_setting('transaction_read_only')='on'
   AND EXISTS (SELECT 1 FROM pg_stat_wal_receiver WHERE status='streaming')`)
	return pair
}

// Do not accept the temporary initdb server. All probes connect locally
// inside the designated node. Neither database exposes a TCP listener.
func (p *recoveryPostgres) require(t *testing.T, parent context.Context, node *recoveryNode, phase, query string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	for {
		out, err := exec.CommandContext(ctx, "docker", "exec", "--user", "postgres", node.id, "sh", "-ec", `
            test "$(cat /proc/1/comm)" = postgres
            exec psql -XAtqw -v ON_ERROR_STOP=1 -U dataground -d dg_checkpoint_fixture -c "$1"
        `, "probe", query).Output()
		if err == nil && strings.TrimSpace(string(out)) == "t" {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("database did not confirm %s", phase)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (p *recoveryPostgres) sql(node *recoveryNode, query string) string {
	return p.docker("exec", "--user", "postgres", node.id, "psql", "-XAtqw", "-v", "ON_ERROR_STOP=1", "-U", "dataground", "-d", "dg_checkpoint_fixture", "-c", query)
}

// Pausing replay is asynchronous. Wait for the pause itself before the
// application writes so that the test cannot pass on a caught-up standby.
func (p *recoveryPostgres) pauseReplay(t *testing.T, ctx context.Context) {
	t.Helper()
	p.sql(p.standby, "SELECT pg_wal_replay_pause()")
	p.require(t, ctx, p.standby, "paused replay", `SELECT pg_is_in_recovery() AND pg_get_wal_replay_pause_state()='paused'`)
}

// A received record may still be invisible to readers. Require durable
// receipt before primary loss and actual replay before promotion.
func (p *recoveryPostgres) promote(t *testing.T, ctx context.Context) string {
	t.Helper()
	primary, standby := p.primary, p.standby
	boundary := p.sql(primary, `SELECT system_identifier,timeline_id,pg_current_wal_flush_lsn()
        FROM pg_control_system(),pg_control_checkpoint() WHERE NOT pg_is_in_recovery()`)
	fields := regexp.MustCompile(`^([0-9]+)\|([1-9][0-9]*)\|([0-9A-F]+/[0-9A-F]+)$`).FindStringSubmatch(boundary)
	if fields == nil {
		t.Fatal("invalid primary WAL boundary")
	}
	systemID, timeline, flushedLSN := fields[1], fields[2], fields[3]
	sameCluster := "(SELECT system_identifier FROM pg_control_system()) = " + systemID
	target := "'" + flushedLSN + "'::pg_lsn"
	replayed := "pg_last_wal_replay_lsn() >= " + target
	p.require(t, ctx, standby, "durable receipt with replay lag", `SELECT pg_is_in_recovery()
        AND pg_get_wal_replay_pause_state()='paused'
        AND pg_last_wal_receive_lsn() >= `+target+" AND NOT ("+replayed+") AND "+sameCluster)
	if p.docker("kill", "--signal=KILL", primary.id) != primary.id || p.docker("wait", primary.id) != "137" || p.docker("rm", "-v", primary.id) != primary.id {
		t.Fatal("primary removal unconfirmed")
	}
	primary.removed = true
	p.sql(standby, "SELECT pg_wal_replay_resume()")
	p.require(t, ctx, standby, "standby replay after primary loss", "SELECT pg_is_in_recovery() AND "+sameCluster+" AND "+replayed)
	p.docker("exec", "--user", "postgres", standby.id, "sh", "-ec", `pg_ctl promote -D "$PGDATA" -w -t 30`)
	p.sql(standby, "CHECKPOINT")
	p.require(t, ctx, standby, "writable successor", `SELECT NOT pg_is_in_recovery() AND current_setting('transaction_read_only')='off'
        AND (SELECT timeline_id FROM pg_control_checkpoint()) > `+timeline+" AND "+sameCluster+" AND "+replayed)
	return standby.socket
}
