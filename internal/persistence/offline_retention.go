package persistence

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
)

// CheckpointKeyring comes from the operator, outside the database. Only the
// active generation encrypts. Earlier generations are for bounded read overlap.
type CheckpointKeyring struct {
	Active    int64
	Keys      map[int64][32]byte
	Retention time.Duration
}

type checkpointKeys struct {
	active      int64
	ciphers     map[int64]cipher.AEAD
	fingerprint [32]byte
	retention   time.Duration
}

func (r CheckpointKeyring) freeze() (checkpointKeys, error) {
	if r.Active <= 0 || r.Retention < time.Second || r.Keys[r.Active] == ([32]byte{}) {
		return checkpointKeys{}, authz.ErrInvalid
	}
	keys := checkpointKeys{active: r.Active, ciphers: make(map[int64]cipher.AEAD), retention: r.Retention}
	seen := map[[32]byte]bool{}
	for generation, key := range r.Keys {
		if generation <= 0 || generation > r.Active || key == ([32]byte{}) || seen[key] {
			return checkpointKeys{}, authz.ErrInvalid
		}
		seen[key] = true
		block, err := aes.NewCipher(key[:])
		if err != nil {
			return checkpointKeys{}, err
		}
		aead, err := cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return checkpointKeys{}, err
		}
		keys.ciphers[generation] = aead
		if generation == r.Active {
			keys.fingerprint = sha256.Sum256(key[:])
		}
	}
	return keys, nil
}

func isCheckpointSave(action authz.CheckpointAction) bool {
	return action == authz.SaveCheckpoint || action == authz.SaveWorkspaceCheckpoint || action == authz.SaveHistoryCheckpoint || action == authz.SaveHostedCheckpoint
}

func lifetimeAAD(aad []byte, generation int64, expiry time.Time) []byte {
	data := binary.BigEndian.AppendUint64(aad, uint64(generation))
	return binary.BigEndian.AppendUint64(data, uint64(expiry.UnixMicro()))
}

func (s *OfflineCheckpointStore) writeCheckpoint(ctx context.Context, tx pgx.Tx, a checkpointAttempt, aad, plain []byte) error {
	t := a.target
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM offline_checkpoints
        WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3)`, t.IsolationDomainID, t.SessionID, t.CheckpointID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		previous, err := s.open(ctx, tx, a, aad)
		if err != nil {
			return err
		}
		defer clear(previous)
		if !bytes.Equal(previous, plain) {
			return ErrCheckpointUnavailable
		}
		return nil
	}
	fingerprint := sha256.Sum256(append([]byte(t.IsolationDomainID), s.keys.fingerprint[:]...))
	var now time.Time
	var stale bool
	err := tx.QueryRow(ctx, `WITH latest AS (
        SELECT key_generation,key_fingerprint FROM offline_checkpoints
        WHERE isolation_domain_id=$1 AND key_generation IS NOT NULL ORDER BY key_generation DESC LIMIT 1
    )
    SELECT clock_timestamp(), EXISTS (
        SELECT 1 FROM latest WHERE key_generation>$2 OR (key_generation=$2 AND key_fingerprint<>$3)
    ) OR EXISTS (
        SELECT 1 FROM offline_checkpoints WHERE isolation_domain_id=$1 AND key_fingerprint=$3 AND key_generation<>$2
    )`,
		t.IsolationDomainID, s.keys.active, fingerprint[:]).Scan(&now, &stale)
	if err != nil {
		return err
	}
	if stale {
		return ErrCheckpointUnavailable
	}
	expires := now.Add(s.keys.retention).Truncate(time.Microsecond)
	sealed := s.keys.ciphers[s.keys.active].Seal(nil, nil, plain, lifetimeAAD(aad, s.keys.active, expires))
	_, err = tx.Exec(ctx, `INSERT INTO offline_checkpoints
        (isolation_domain_id,session_id,checkpoint_id,correlation_id,envelope,contract,key_generation,key_fingerprint,saved_at,expires_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, a.correlation, sealed, a.action.Contract(), s.keys.active, fingerprint[:], now, expires)
	return err
}

func (s *OfflineCheckpointStore) open(ctx context.Context, tx pgx.Tx, a checkpointAttempt, aad []byte) ([]byte, error) {
	t := a.target
	var envelope []byte
	var generation int64
	var expires *time.Time
	err := tx.QueryRow(ctx, `SELECT envelope,COALESCE(key_generation,1),expires_at FROM offline_checkpoints
        WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3 AND contract=$4
          AND envelope IS NOT NULL AND (expires_at IS NULL OR expires_at>clock_timestamp())`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, a.action.Contract()).Scan(&envelope, &generation, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCheckpointUnavailable
	}
	if err != nil {
		return nil, err
	}
	aead := s.keys.ciphers[generation]
	if aead == nil {
		return nil, ErrCheckpointUnavailable
	}
	// Pre-98 rows used the original external key and no lifetime suffix.
	if expires != nil {
		aad = lifetimeAAD(aad, generation, *expires)
	}
	plain, err := aead.Open(nil, nil, envelope, aad)
	if err != nil {
		return nil, ErrCheckpointUnavailable
	}
	return plain, nil
}

// PurgeExpiredCheckpoint is intentionally target-specific. The dedicated
// policy cannot restore content and the purge never decrypts it.
func (s *OfflineCheckpointStore) PurgeExpiredCheckpoint(ctx context.Context, t authz.CheckpointTarget, credential []byte) error {
	a, err := s.enter(ctx, t, credential, authz.PurgeExpiredCheckpoint)
	if err != nil {
		return err
	}
	return s.authorize(ctx, a, authz.CheckpointEffect, func(tx pgx.Tx) error {
		var purged bool
		err := tx.QueryRow(ctx, `SELECT purge_correlation IS NOT NULL FROM offline_checkpoints
            WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3 AND expires_at<=clock_timestamp()`,
			t.IsolationDomainID, t.SessionID, t.CheckpointID).Scan(&purged)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCheckpointUnavailable
		}
		if err != nil || purged {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE offline_checkpoints SET envelope=NULL,purge_correlation=$4
            WHERE isolation_domain_id=$1 AND session_id=$2 AND checkpoint_id=$3`,
			t.IsolationDomainID, t.SessionID, t.CheckpointID, a.correlation)
		return err
	})
}
