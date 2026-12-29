package persistence

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/asabla/dataground/internal/authz"
)

// OwnerStopped is a trusted observation of irreversible exclusion of the
// exact owner and confirmed exit of its process. It must never infer exit
// from a missing reply, lease timeout or PID lookup.
type OwnerStopped func(context.Context, authz.CheckpointTarget, string, [32]byte) bool

func (s OfflineCheckpointStore) WithOwnerRecovery(policy CurrentCheckpointPolicy, stopped OwnerStopped) *OfflineCheckpointStore {
	s.ownerPolicy = policy
	s.ownerStopped = stopped
	return &s
}

// ReplaceWorkspaceStartup can issue one new launch ID before attachment.
// A lost commit reply permits observation, never replay of the launch.
func (s *OfflineCheckpointStore) ReplaceWorkspaceStartup(ctx context.Context, t authz.CheckpointTarget, credential []byte, verify func(context.Context) ([32]byte, error), previous string) (string, error) {
	if !s.NativeHistoryEnabled() || s.ownerPolicy == nil || s.ownerStopped == nil || verify == nil || previous == "" {
		return "", authz.ErrInvalid
	}
	a, err := s.enter(ctx, t, credential, authz.ReplaceOfflineOwner)
	if err != nil {
		return "", err
	}
	binding, err := verify(ctx)
	if err != nil {
		return "", err
	}
	if binding == ([32]byte{}) || !s.ownerStopped(ctx, t, previous, binding) {
		return "", ErrCheckpointUnavailable
	}
	// The replacement grant cannot decrypt a checkpoint on its own. Check
	// current restore authority and the envelope under the original scope.
	pending, err := s.PendingWorkspaceStartup(ctx, t, credential, func(ctx context.Context) ([32]byte, error) {
		current, err := verify(ctx)
		if err != nil {
			return [32]byte{}, err
		}
		if current != binding {
			return [32]byte{}, ErrCheckpointUnavailable
		}
		return current, nil
	})
	if err != nil {
		return "", err
	}
	if pending != previous {
		return "", ErrCheckpointUnavailable
	}
	err = s.authorize(ctx, a, authz.CheckpointEffect, func(tx pgx.Tx) error {
		original := a
		original.action = authz.RestoreHistoryCheckpoint
		var live string
		if err := pendingOwner(ctx, tx, original, &live); err != nil {
			return err
		}
		if live != previous {
			return ErrCheckpointUnavailable
		}
		result, err := tx.Exec(ctx, `INSERT INTO offline_owner_replacements
            (isolation_domain_id,session_id,checkpoint_id,prior_attempt,correlation_id)
            VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, t.IsolationDomainID, t.SessionID, t.CheckpointID, previous, a.correlation)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return ErrCheckpointUnavailable
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return a.correlation, nil
}
