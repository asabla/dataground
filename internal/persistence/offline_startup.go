package persistence

import (
	"bytes"
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/workspace"
)

// BeginWorkspaceStartup releases only the archive. The consumption correlation
// identifies the sole permitted launch, even if its acknowledgement is lost.
func (s *OfflineCheckpointStore) BeginWorkspaceStartup(ctx context.Context, t authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error)) ([]byte, string, error) {
	data, id, err := s.consume(ctx, t, credential, s.restoreAction(), verify, true)
	defer clear(data)
	if err != nil {
		return nil, "", err
	}
	_, archive, err := workspace.SplitCheckpoint(data)
	if err != nil {
		return nil, "", ErrCheckpointUnavailable
	}
	return bytes.Clone(archive), id, nil
}

// PendingWorkspaceStartup conveys no launch authority. Multiple observers
// may see the same ID. Only one can obtain the continuation.
func (s *OfflineCheckpointStore) PendingWorkspaceStartup(ctx context.Context, t authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error)) (string, error) {
	id, _, err := s.startup(ctx, t, credential, verify, "")
	return id, err
}

func (s *OfflineCheckpointStore) ClaimWorkspaceStartup(ctx context.Context, t authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error), launchID string) ([]byte, error) {
	if launchID == "" {
		return nil, authz.ErrInvalid
	}
	_, metadata, err := s.startup(ctx, t, credential, verify, launchID)
	return metadata, err
}

func (s *OfflineCheckpointStore) startup(ctx context.Context, t authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error), claimID string) (string, []byte, error) {
	if verify == nil {
		return "", nil, authz.ErrInvalid
	}
	attempt, err := s.enter(ctx, t, credential, s.restoreAction())
	if err != nil {
		return "", nil, err
	}
	// Archive release, read-back and final attachment each require current
	// destination authority. A prior recovery grant cannot authorize a retry.
	var recovery checkpointAttempt
	if s.destination() {
		recovery, err = s.enterRecovery(ctx, attempt, credential)
		if err != nil {
			return "", nil, err
		}
	}
	binding, err := verify(ctx)
	if err != nil {
		return "", nil, err
	}
	aad, err := attempt.associatedData(binding)
	if err != nil {
		return "", nil, err
	}
	var id string
	var metadata []byte
	err = s.authorize(ctx, attempt, authz.CheckpointEffect, func(tx pgx.Tx) error {
		if s.destination() {
			if err := s.decide(ctx, tx, recovery, authz.CheckpointEffect); err != nil {
				return err
			}
		}
		if err := pendingOwner(ctx, tx, attempt, &id); err != nil {
			return err
		}
		if claimID != "" && claimID != id {
			return ErrCheckpointUnavailable
		}
		data, err := s.open(ctx, tx, attempt, aad)
		if err != nil {
			return err
		}
		defer clear(data)
		continuation, _, err := workspace.SplitCheckpoint(data)
		if err != nil {
			return ErrCheckpointUnavailable
		}
		if claimID == "" {
			return nil
		}
		result, err := tx.Exec(ctx, `INSERT INTO offline_checkpoint_attachments
            (isolation_domain_id,session_id,checkpoint_id,correlation_id)
            VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
			t.IsolationDomainID, t.SessionID, t.CheckpointID, attempt.correlation)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return ErrCheckpointUnavailable
		}
		metadata = bytes.Clone(continuation)
		return nil
	})
	if err != nil {
		clear(metadata)
		return "", nil, err
	}
	return id, metadata, nil
}

func pendingOwner(ctx context.Context, tx pgx.Tx, attempt checkpointAttempt, id *string) error {
	t := attempt.target
	err := tx.QueryRow(ctx, `SELECT COALESCE(r.correlation_id,c.correlation_id)
            FROM offline_checkpoint_consumptions c
            JOIN offline_checkpoint_decisions d USING (isolation_domain_id,session_id,checkpoint_id,correlation_id,phase)
            LEFT JOIN offline_owner_replacements r USING (isolation_domain_id,session_id,checkpoint_id)
            LEFT JOIN offline_checkpoint_attachments a USING (isolation_domain_id,session_id,checkpoint_id)
            LEFT JOIN offline_owner_fences f USING (isolation_domain_id,session_id,checkpoint_id)
            WHERE (f.checkpoint_id IS NULL OR r.correlation_id IS NOT NULL)
              AND c.isolation_domain_id=$1 AND c.session_id=$2 AND c.checkpoint_id=$3
              AND c.staged_startup AND a.checkpoint_id IS NULL
              AND d.actor_id=$4 AND d.actor_kind=$5 AND d.outcome='allowed' AND d.action=$6
              AND (d.source_host IS NULL OR (d.source_host=$7 AND d.destination_host=$8
                  AND $9=CASE WHEN r.correlation_id IS NULL THEN d.source_host ELSE d.destination_host END))`,
		t.IsolationDomainID, t.SessionID, t.CheckpointID, attempt.actor.ID(), attempt.actor.Kind(), attempt.action, attempt.route.Source, attempt.route.Destination, attempt.localHost).Scan(id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCheckpointUnavailable
	}
	if err != nil {
		return err
	}
	return nil
}
