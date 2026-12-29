package persistence_test

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/persistence"
)

func (f *checkpointFixture) rotating(t *testing.T, ring persistence.CheckpointKeyring) *persistence.OfflineCheckpointStore {
	t.Helper()
	store, err := persistence.NewRotatingCheckpointStore(persistence.NewRepository(f.pool), f.accounts, func(context.Context, authz.CheckpointTarget) *authz.CheckpointPolicy { return f.policy }, ring)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestOfflineCheckpointRotation(t *testing.T) {
	f := newCheckpointFixture(t)
	ctx := t.Context()
	token := []byte("owner")
	first := f.target
	old := f.store(t, f.pool)
	if err := old.Save(ctx, first, token, prepareCheckpoint); err != nil {
		t.Fatal(err)
	}
	var next, other [32]byte
	rand.Read(next[:])
	rand.Read(other[:])
	ring := persistence.CheckpointKeyring{Active: 2, Keys: map[int64][32]byte{1: f.key, 2: next}, Retention: time.Hour}
	overlap := f.rotating(t, ring)
	delete(ring.Keys, 1)
	rotated := f.rotating(t, ring)
	if err := overlap.Save(ctx, first, token, prepareCheckpoint); err != nil {
		t.Fatal(err)
	}
	var unchanged bool
	if err := f.pool.QueryRow(ctx, `SELECT key_generation=1 AND expires_at-saved_at=interval '24 hours' FROM offline_checkpoints`).Scan(&unchanged); err != nil || !unchanged {
		t.Fatal("retry changed generation or expiry", err)
	}
	if plain, err := rotated.Consume(ctx, first, token, verifyCheckpoint); !errors.Is(err, persistence.ErrCheckpointUnavailable) || plain != nil {
		t.Fatal("read with retired key", err)
	}
	if plain, err := overlap.Consume(ctx, first, token, verifyCheckpoint); err != nil || string(plain) != privateCheckpoint {
		t.Fatal("lost old checkpoint during rotation", err)
	}
	f.target.CheckpointID = identity.New("cpt")
	f.setPolicy(t, `permit(principal,action,resource);`)
	if err := rotated.Save(ctx, f.target, token, prepareCheckpoint); err != nil {
		t.Fatal(err)
	}
	if plain, err := old.Consume(ctx, f.target, token, verifyCheckpoint); !errors.Is(err, persistence.ErrCheckpointUnavailable) || plain != nil {
		t.Fatal("old writer read new checkpoint", err)
	}
	if plain, err := overlap.Consume(ctx, f.target, token, verifyCheckpoint); err != nil || string(plain) != privateCheckpoint {
		t.Fatal("rotated key unavailable", err)
	}
	f.target.CheckpointID = identity.New("cpt")
	f.setPolicy(t, `permit(principal,action,resource);`)
	for _, candidate := range []persistence.CheckpointKeyring{
		{Active: 1, Keys: map[int64][32]byte{1: f.key}, Retention: time.Hour},
		{Active: 2, Keys: map[int64][32]byte{2: other}, Retention: time.Hour},
		{Active: 3, Keys: map[int64][32]byte{3: f.key}, Retention: time.Hour},
	} {
		if err := f.rotating(t, candidate).Save(ctx, f.target, token, prepareCheckpoint); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
			t.Fatal("accepted rollback or key substitution", err)
		}
	}
}

func TestOfflineCheckpointExpiryAndPurge(t *testing.T) {
	f := newCheckpointFixture(t)
	ctx := t.Context()
	token := []byte("owner")
	store := f.rotating(t, persistence.CheckpointKeyring{Active: 1, Keys: map[int64][32]byte{1: f.key}, Retention: 2 * time.Second})
	if err := store.Save(ctx, f.target, token, prepareCheckpoint); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE offline_checkpoints SET expires_at=clock_timestamp()+interval '1 hour'`); err == nil {
		t.Fatal("mutable lifetime")
	}
	var next [32]byte
	rand.Read(next[:])
	purge := f.rotating(t, persistence.CheckpointKeyring{Active: 2, Keys: map[int64][32]byte{2: next}, Retention: time.Hour})
	grant := func(source string) {
		t.Helper()
		policy, err := authz.NewCheckpointPurgePolicy(f.target, "purge", []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		f.policy = policy
	}
	grant(`permit(principal,action,resource);`)
	if err := purge.PurgeExpiredCheckpoint(ctx, f.target, token); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("early purge", err)
	}
	if _, err := f.pool.Exec(ctx, `SELECT pg_sleep(GREATEST(0,extract(epoch FROM expires_at-clock_timestamp()))) FROM offline_checkpoints`); err != nil {
		t.Fatal(err)
	}
	f.setPolicy(t, `permit(principal,action,resource);`)
	if plain, err := store.Consume(ctx, f.target, token, verifyCheckpoint); !errors.Is(err, persistence.ErrCheckpointUnavailable) || plain != nil {
		t.Fatal("read expired bytes", err)
	}
	if err := store.PurgeExpiredCheckpoint(ctx, f.target, token); !errors.Is(err, authz.ErrUnavailable) {
		t.Fatal("restore policy allowed purge", err)
	}
	grant(`permit(principal,action,resource) when {context.phase == "entry"};`)
	if err := purge.PurgeExpiredCheckpoint(ctx, f.target, token); !errors.Is(err, authz.ErrDenied) {
		t.Fatal("missing purge effect check", err)
	}
	var intact bool
	if err := f.pool.QueryRow(ctx, `SELECT envelope IS NOT NULL FROM offline_checkpoints`).Scan(&intact); err != nil || !intact {
		t.Fatal("lost bytes before authorized purge", err)
	}
	grant(`permit(principal,action,resource);`)
	var original string
	for i := range 2 {
		if err := purge.PurgeExpiredCheckpoint(ctx, f.target, token); err != nil {
			t.Fatal(err)
		}
		var receipt string
		if err := f.pool.QueryRow(ctx, `SELECT purge_correlation FROM offline_checkpoints c JOIN offline_checkpoint_decisions d
          USING(isolation_domain_id,session_id,checkpoint_id,phase) WHERE c.envelope IS NULL AND d.correlation_id=c.purge_correlation
          AND d.action='purgeExpiredCheckpoint' AND d.outcome='allowed'`).Scan(&receipt); err != nil || receipt == "" || i > 0 && receipt != original {
			t.Fatal("missing or replaced purge receipt", err)
		}
		original = receipt
	}
	f.setPolicy(t, `permit(principal,action,resource);`)
	if err := store.Save(ctx, f.target, token, prepareCheckpoint); !errors.Is(err, persistence.ErrCheckpointUnavailable) {
		t.Fatal("recreated purged checkpoint", err)
	}
}

// Produce a v1 row with the original associated data before applying the
// lifetime migration. Backfilling an expiry or switching formats would lose it.
func TestOfflineCheckpointLegacyMigration(t *testing.T) {
	ctx := t.Context()
	f := newCheckpointFixture(t)
	db, err := persistence.OpenSQL(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := persistence.MigrateDownTo(ctx, db, 97); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := persistence.MigrateUp(ctx, db); err != nil {
			t.Error(err)
		}
	}()
	aad, err := json.Marshal(struct {
		Version string
		Target  authz.CheckpointTarget
		Binding [32]byte
	}{authz.CheckpointContract, f.target, [32]byte{1}})
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(f.key[:])
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		t.Fatal(err)
	}
	envelope := aead.Seal(nil, nil, []byte(privateCheckpoint), aad)
	target := f.target
	_, err = f.pool.Exec(ctx, `WITH saved AS (
      INSERT INTO offline_checkpoint_decisions
        (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase,action,actor_id,actor_kind,policy_contract,policy_set_id,policy_digest,outcome)
      VALUES ($1,$2,$3,$4,'effect','saveCheckpoint','synthetic_owner','human',$5,'fixture','sha256:'||repeat('a',64),'allowed')
      RETURNING isolation_domain_id,session_id,checkpoint_id,correlation_id
    ) INSERT INTO offline_checkpoints(isolation_domain_id,session_id,checkpoint_id,correlation_id,envelope,saved_at)
    SELECT saved.*,$6,clock_timestamp()-interval '7 days' FROM saved`, target.IsolationDomainID, target.SessionID, target.CheckpointID, identity.New("cor"), authz.CheckpointContract, envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err := persistence.MigrateUp(ctx, db); err != nil {
		t.Fatal(err)
	}
	if plain, err := f.store(t, f.pool).Consume(ctx, target, []byte("owner"), verifyCheckpoint); err != nil || string(plain) != privateCheckpoint {
		t.Fatal("lost pre-migration checkpoint", err)
	}
}
