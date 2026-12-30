package persistence

import (
	"bytes"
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
	if !s.NativeHistoryEnabled() || s.hosted() || s.ownerPolicy == nil || s.witnessKey == ([32]byte{}) || verify == nil {
		return "", authz.ErrInvalid
	}
	_, id, err := s.replaceOwner(ctx, t, credential, verify)
	return id, err
}

// RecoverHostStartup releases only the installation archive to the configured
// destination, once. The continuation stays sealed until attachment.
func (s *OfflineCheckpointStore) RecoverHostStartup(ctx context.Context, t authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error)) ([]byte, string, error) {
	if !s.destination() || verify == nil {
		return nil, "", authz.ErrInvalid
	}
	return s.replaceOwner(ctx, t, credential, verify)
}

func (s *OfflineCheckpointStore) enterRecovery(ctx context.Context, restore checkpointAttempt, credential []byte) (checkpointAttempt, error) {
	action := authz.ReplaceOfflineOwner
	if s.destination() {
		action = authz.RecoverHostedCheckpoint
	}
	a, err := s.enter(ctx, restore.target, credential, action)
	if err != nil {
		return checkpointAttempt{}, err
	}
	if restore.actor.ID() != a.actor.ID() || restore.actor.Kind() != a.actor.Kind() {
		return checkpointAttempt{}, authz.ErrDenied
	}
	return a, nil
}

func (s *OfflineCheckpointStore) replaceOwner(ctx context.Context, t authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error)) ([]byte, string, error) {
	restore, err := s.enter(ctx, t, credential, s.restoreAction())
	if err != nil {
		return nil, "", err
	}
	a, err := s.enterRecovery(ctx, restore, credential)
	if err != nil {
		return nil, "", err
	}
	binding, err := verify(ctx)
	if err != nil {
		return nil, "", err
	}
	aad, err := restore.associatedData(binding)
	if err != nil {
		return nil, "", err
	}
	var archive []byte
	err = s.authorize(ctx, a, authz.CheckpointEffect, func(tx pgx.Tx) error {
		if err := s.decide(ctx, tx, restore, authz.CheckpointEffect); err != nil {
			return err
		}
		prior, pin, err := s.fencedAttempt(ctx, tx, restore, binding)
		if err != nil {
			return err
		}
		data, err := s.open(ctx, tx, restore, aad)
		if err != nil {
			return err
		}
		defer clear(data)
		_, files, err := workspace.SplitCheckpoint(data)
		if err != nil {
			return ErrCheckpointUnavailable
		}
		_, err = tx.Exec(ctx, `INSERT INTO offline_owner_replacements
            (isolation_domain_id,session_id,checkpoint_id,prior_attempt,correlation_id,witness_key)
            VALUES ($1,$2,$3,$4,$5,$6)`, t.IsolationDomainID, t.SessionID, t.CheckpointID, prior, a.correlation, pin[:])
		if err == nil && s.destination() {
			archive = bytes.Clone(files)
		}
		return err
	})
	if err != nil {
		clear(archive)
		return nil, "", err
	}
	return archive, a.correlation, nil
}

func (s *OfflineCheckpointStore) fencedAttempt(ctx context.Context, tx pgx.Tx, restore checkpointAttempt, binding [32]byte) (string, [32]byte, error) {
	t := restore.target
	fence := authz.OwnerFence{Target: t, Binding: binding}
	pin, contract := s.witnessKey, authz.OwnerFenceContract
	if s.destination() {
		pin, contract = s.route.WitnessKey, authz.HostFenceContract
	}
	var signature []byte
	err := tx.QueryRow(ctx, `SELECT f.prior_attempt,f.signature FROM offline_owner_fences f
        LEFT JOIN offline_owner_replacements r USING (isolation_domain_id,session_id,checkpoint_id)
        LEFT JOIN offline_checkpoint_attachments a USING (isolation_domain_id,session_id,checkpoint_id)
        JOIN offline_checkpoint_decisions d ON (d.isolation_domain_id,d.session_id,d.checkpoint_id,d.correlation_id,d.phase)
          =(f.isolation_domain_id,f.session_id,f.checkpoint_id,f.prior_attempt,f.phase)
        WHERE f.isolation_domain_id=$1 AND f.session_id=$2 AND f.checkpoint_id=$3
          AND f.binding=$4 AND f.witness_key=$5 AND f.contract=$6
          AND d.actor_id=$7 AND d.actor_kind=$8 AND d.outcome='allowed' AND d.action=$9
          AND r.checkpoint_id IS NULL AND a.checkpoint_id IS NULL`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, binding[:], pin[:], contract, restore.actor.ID(), restore.actor.Kind(), restore.action).Scan(&fence.AttemptID, &signature)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", pin, ErrCheckpointUnavailable
	}
	if err != nil {
		return "", pin, err
	}
	if s.destination() {
		if !fence.VerifiedForHost(s.route, signature) {
			return "", pin, ErrCheckpointUnavailable
		}
	} else if !fence.VerifiedBy(pin, signature) {
		return "", pin, ErrCheckpointUnavailable
	}
	return fence.AttemptID, pin, nil
}
