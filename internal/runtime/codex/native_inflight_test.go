package codex_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/asabla/dataground/internal/persistence"
)

const (
	uncommittedWrite = "inflight-before-commit"
	lostCommitReply  = "inflight-lost-ack"
)

// Only the isolated fixture primary gets this trigger. Both cases execute
// the real reconciliation transaction through the outcome insert. The
// runner observes the backend wait, never a timer or client disconnect.
func (p *recoveryPostgres) interruptWrite(t *testing.T, ctx context.Context, worker *exec.Cmd, failure string) string {
	t.Helper()
	var barrier, waiting string
	switch failure {
	case uncommittedWrite:
		barrier = "PERFORM pg_sleep(120);"
		waiting = "wait_event='PgSleep' AND backend_xid IS NOT NULL"
	case lostCommitReply:
		// The standby still flushes WAL, but paused replay prevents a remote
		// apply acknowledgement. Only the outcome transaction waits for apply.
		p.sql(p.primary, "ALTER SYSTEM SET synchronous_standby_names = '*'")
		p.sql(p.primary, "SELECT pg_reload_conf()")
		p.require(t, ctx, p.primary, "synchronous standby", `SELECT count(*)=1 FROM pg_stat_replication
        WHERE state='streaming' AND sync_state='sync'`)
		barrier = "PERFORM set_config('synchronous_commit','remote_apply',true);"
		waiting = "wait_event='SyncRep' AND lower(query)='commit'"
	default:
		t.Fatal("unknown reconciliation fault")
	}
	p.sql(p.primary, `CREATE FUNCTION hold_fixture_outcome() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN
            `+barrier+`
            RETURN NEW;
        END; $$;
        CREATE TRIGGER hold_fixture_outcome AFTER INSERT ON offline_followup_outcomes
        FOR EACH ROW WHEN (current_setting('application_name')='dg-inflight')
        EXECUTE FUNCTION hold_fixture_outcome()`)
	var out bytes.Buffer
	worker.Stdout = &out
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if worker.ProcessState == nil {
			_ = worker.Process.Kill()
			_ = worker.Wait()
		}
	}()
	p.require(t, ctx, p.primary, "blocked reconciliation "+failure, `SELECT count(*)=1 FROM pg_stat_activity a
        WHERE application_name='dg-inflight' AND state='active'
          AND EXISTS (SELECT 1 FROM pg_locks WHERE pid=a.pid AND granted
              AND relation='offline_followup_outcomes'::regclass AND mode='RowExclusiveLock')
          AND `+waiting)
	socket := p.promote(t, ctx)
	if err := worker.Wait(); err != nil || out.String() != "PASS\n" {
		t.Fatal("worker did not confirm an interrupted database write", err)
	}
	return socket
}

// Use the normal pool settings with a distinct backend name so only this
// worker trips the barrier. A failed commit must not release a result.
func (f supervisorFixture) writeDuringFailover(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	config := pool.Config()
	config.ConnConfig.RuntimeParams["application_name"] = "dg-inflight"
	writer, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("missing reconciliation pool")
	}
	defer writer.Close()
	vault := f.vault(t, writer, "reconciled")
	status, err := vault.ReconcileRelocatedFollowup(ctx, f.Scope, f.followupTarget(t), f.Credential[:])
	disconnected := errors.Is(err, pgconn.ErrConnClosed) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
	if status != "" || !disconnected {
		t.Fatalf("expected a connection loss with no released outcome, got %T", err)
	}
}

// Inspect durable rows before taking the next lease. An uncommitted write
// leaves neither receipt. A lost acknowledgement leaves both on the prior
// token and a retry must observe that exact transfer.
func (input recoveryInput) retryReconciliation(t *testing.T, ctx context.Context, url, root string) {
	t.Helper()
	f := input.Fixture
	if input.CrashAt != afterObservation || !f.PriorRoute.Valid() || !f.RecordedOnly || input.Signature != ([64]byte{}) {
		t.Fatal("unexpected retry fixture")
	}
	requireAbsentScratch(t, root)
	defer requireAbsentScratch(t, root)
	pool, err := persistence.OpenPool(ctx, url)
	if err != nil {
		t.Fatal("missing successor pool")
	}
	defer pool.Close()
	want := 0
	switch input.WriteFailure {
	case lostCommitReply:
		want = 1
	case uncommittedWrite:
	default:
		t.Fatal("unknown retry state")
	}
	interrupted := f.checkWriteHistory(t, ctx, pool, input.EvidenceDigest, want)
	f.Invocation = f.claimRecovery(t, ctx, url, true)
	token := f.Invocation.Claim.FencingToken
	if token <= interrupted {
		t.Fatal("retry did not advance the lease")
	}
	if want == 1 {
		token = interrupted
	}
	target := f.followupTarget(t)
	repo := persistence.NewRepository(pool)
	changeFixtureGrant(t, ctx, repo, target.IsolationDomainID, f.Invocation.Scope.RevisionID, 4, "revoke")
	vault := f.vault(t, pool, "reconciled")
	if status, err := vault.ReconcileRelocatedFollowup(ctx, f.Scope, target, f.Credential[:]); status != "" || !errors.Is(err, persistence.ErrProviderCredentialUnauthorized) {
		t.Fatal("revoked retry released an outcome", err)
	}
	f.checkWriteHistory(t, ctx, pool, input.EvidenceDigest, want)
	changeFixtureGrant(t, ctx, repo, target.IsolationDomainID, f.Invocation.Scope.RevisionID, 5, "activate")
	for range 2 {
		f.assertReconciliation(t, ctx, pool, vault, "reconciled", token)
	}
	f.checkWriteHistory(t, ctx, pool, input.EvidenceDigest, 1)
}

func (f supervisorFixture) checkWriteHistory(t *testing.T, ctx context.Context, pool *pgxpool.Pool, digest [32]byte, want int) int64 {
	t.Helper()
	var observations, transfers, outcomes int
	var interrupted int64
	var linked bool
	err := pool.QueryRow(ctx, `SELECT count(DISTINCT e.reservation_id),count(x.correlation_id),count(o.status),
               max(h.last_fencing_token)+1,
               bool_and(o.status IS NULL OR (o.status=e.status AND o.transfer_id=x.correlation_id
                  AND o.correlation_id=e.reservation_id))
        FROM offline_followup_observations e
        JOIN offline_followup_fences h USING(isolation_domain_id,session_id,checkpoint_id,reservation_id)
        LEFT JOIN offline_followup_transfers x USING(isolation_domain_id,session_id,checkpoint_id,reservation_id)
        LEFT JOIN offline_followup_outcomes o USING(isolation_domain_id,session_id,checkpoint_id)
        WHERE e.isolation_domain_id=$1 AND e.session_id=$2 AND e.checkpoint_id=$3 AND e.evidence_digest=$4
          AND e.status='completed' AND h.replacement_host=$5`,
		f.Scope.IsolationDomainID, f.Scope.SessionID, f.CheckpointID, digest[:], f.Host).Scan(&observations, &transfers, &outcomes, &interrupted, &linked)
	if err != nil || !linked || observations != 1 || transfers != want || outcomes != want {
		t.Fatal("unexpected durable write history", observations, transfers, outcomes, err)
	}
	return interrupted
}
