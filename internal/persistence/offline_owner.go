package persistence

import (
	"context"
	"crypto/ed25519"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/workspace"
)

// The verifier pin comes from the operator, never from the stored receipt.
func (s OfflineCheckpointStore) WithOwnerRecovery(policy CurrentCheckpointPolicy, pin [ed25519.PublicKeySize]byte) *OfflineCheckpointStore {
	s.ownerPolicy = policy
	s.witnessKey = pin
	return &s
}

// ReplaceWorkspaceStartup can issue one new launch ID before attachment.
// A lost commit reply permits observation, never replay of the launch.
func (s *OfflineCheckpointStore) ReplaceWorkspaceStartup(ctx context.Context, t authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error)) (string, error) {
	if !s.NativeHistoryEnabled() || s.ownerPolicy == nil || s.witnessKey == ([32]byte{}) || verify == nil {
		return "", authz.ErrInvalid
	}
	a, err := s.enter(ctx, t, credential, authz.ReplaceOfflineOwner)
	if err != nil {
		return "", err
	}
	restore, err := s.enter(ctx, t, credential, authz.RestoreHistoryCheckpoint)
	if err != nil {
		return "", err
	}
	if restore.actor.ID() != a.actor.ID() || restore.actor.Kind() != a.actor.Kind() {
		return "", authz.ErrDenied
	}
	binding, err := verify(ctx)
	if err != nil {
		return "", err
	}
	aad, err := restore.associatedData(binding)
	if err != nil {
		return "", err
	}
	err = s.authorize(ctx, a, authz.CheckpointEffect, func(tx pgx.Tx) error {
		// Re-evaluate both grants under the same lock as attachment and
		// witness import. Neither grant alone releases any checkpoint bytes.
		if err := s.decide(ctx, tx, restore, authz.CheckpointEffect); err != nil {
			return err
		}
		fence := authz.OwnerFence{Target: t, Binding: binding}
		var signature []byte
		err := tx.QueryRow(ctx, `SELECT f.prior_attempt,f.signature FROM offline_owner_fences f
            LEFT JOIN offline_owner_replacements r USING (isolation_domain_id,session_id,checkpoint_id)
            LEFT JOIN offline_checkpoint_attachments a USING (isolation_domain_id,session_id,checkpoint_id)
            JOIN offline_checkpoint_decisions d ON (d.isolation_domain_id,d.session_id,d.checkpoint_id,d.correlation_id,d.phase)
              =(f.isolation_domain_id,f.session_id,f.checkpoint_id,f.prior_attempt,f.phase)
            WHERE f.isolation_domain_id=$1 AND f.session_id=$2 AND f.checkpoint_id=$3
              AND f.binding=$4 AND f.witness_key=$5 AND f.contract=$6
              AND d.actor_id=$7 AND d.actor_kind=$8 AND d.outcome='allowed' AND d.action='restoreHistoryCheckpoint'
              AND r.checkpoint_id IS NULL AND a.checkpoint_id IS NULL`,
			t.IsolationDomainID, t.SessionID, t.CheckpointID, binding[:], s.witnessKey[:], authz.OwnerFenceContract, a.actor.ID(), a.actor.Kind()).Scan(&fence.AttemptID, &signature)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrCheckpointUnavailable
		}
		if err != nil {
			return err
		}
		if !fence.VerifiedBy(s.witnessKey, signature) {
			return ErrCheckpointUnavailable
		}
		data, err := s.open(ctx, tx, restore, aad)
		if err != nil {
			return err
		}
		_, _, err = workspace.SplitCheckpoint(data)
		clear(data)
		if err != nil {
			return ErrCheckpointUnavailable
		}
		_, err = tx.Exec(ctx, `INSERT INTO offline_owner_replacements
            (isolation_domain_id,session_id,checkpoint_id,prior_attempt,correlation_id,witness_key)
            VALUES ($1,$2,$3,$4,$5,$6)`, t.IsolationDomainID, t.SessionID, t.CheckpointID, fence.AttemptID, a.correlation, s.witnessKey[:])
		return err
	})
	if err != nil {
		return "", err
	}
	return a.correlation, nil
}
