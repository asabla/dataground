package codex

import (
	"context"
	"errors"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/execution"
)

// The archive and the continuation have different release points. The store
// commits a unique launch before releasing the archive, then a unique attachment
// before releasing the continuation. Observation never releases either.
type WorkspaceStartupStore interface {
	RecoverHostStartup(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error)) ([]byte, string, error)
	ReplaceWorkspaceStartup(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error)) (string, error)
	BeginWorkspaceStartup(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error)) ([]byte, string, error)
	PendingWorkspaceStartup(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error)) (string, error)
	ClaimWorkspaceStartup(context.Context, authz.CheckpointTarget, []byte, func(context.Context) ([32]byte, error), string) ([]byte, error)
}

var ErrStartupUnconfirmed = errors.New("offline startup unconfirmed")

type OfflineLaunch struct {
	HostID    string `json:",omitempty"`
	Target    authz.CheckpointTarget
	AttemptID string
	Binding   [32]byte
}

type OfflineTransport struct {
	Launch  OfflineLaunch
	Session execution.RuntimeSession
}

// The trusted launcher pins the binary and home, and retains an unclaimed
// transport if the reply is lost. Take transfers exclusive ownership of an
// existing, unused transport. It must never start a replacement or return a
// handle shared with any caller, including another observer.
type OfflineLauncher interface {
	Launch(context.Context, OfflineLaunch) (OfflineTransport, error)
	Take(context.Context, OfflineLaunch) (OfflineTransport, error)
}

// StartWorkspaceRestore issues at most one launch. On a lost acknowledgement
// call ObserveWorkspaceRestore with the same scope and original identity.
func (v *OfflineVault) StartWorkspaceRestore(ctx context.Context, scope OfflineScope, id string, credential []byte, launcher OfflineLauncher) (*OfflineSession, error) {
	return v.installAndLaunch(ctx, scope, id, credential, launcher, false)
}

// RecoverOnHost reconstructs both trees on fresh scratch after a signed
// cross-host fence. An interrupted installation cannot repeat the release.
func (v *OfflineVault) RecoverOnHost(ctx context.Context, scope OfflineScope, id string, credential []byte, launcher OfflineLauncher) (*OfflineSession, error) {
	if v == nil || v.hostID == "" || !v.history {
		return nil, ErrCheckpoint
	}
	return v.installAndLaunch(ctx, scope, id, credential, launcher, true)
}

func (v *OfflineVault) installAndLaunch(ctx context.Context, scope OfflineScope, id string, credential []byte, launcher OfflineLauncher, recovery bool) (*OfflineSession, error) {
	target := scope.target(id)
	if ctx == nil || v == nil || v.startup == nil || launcher == nil || !target.Valid() {
		return nil, ErrCheckpoint
	}
	destination := workspaceDestination{scope: scope, withWorkspace: true, history: v.history}
	begin := v.startup.BeginWorkspaceStartup
	if recovery {
		begin = v.startup.RecoverHostStartup
	}
	archive, attempt, err := begin(ctx, target, credential, func(ctx context.Context) ([32]byte, error) {
		binding, err := destination.verify(ctx)
		if err == nil && recovery && !destination.missing {
			return [32]byte{}, ErrCheckpoint
		}
		return binding, err
	})
	defer clear(archive)
	if err != nil {
		return nil, err
	}
	if err := destination.install(ctx, archive); err != nil {
		return nil, err
	}
	// Installation may outlive the original policy. Recheck both the
	// resulting tree and current authority immediately before native launch.
	pending, err := v.startup.PendingWorkspaceStartup(ctx, target, credential, scope.binding)
	if err != nil {
		return nil, err
	}
	if pending != attempt {
		return nil, ErrCheckpoint
	}
	return v.attach(ctx, scope, target, credential, attempt, launcher.Launch)
}

// ReplaceStoppedOwner requires the trusted deployment to have fenced the
// original launch. It reuses the already installed private home and workspace.
func (v *OfflineVault) ReplaceStoppedOwner(ctx context.Context, scope OfflineScope, id string, credential []byte, launcher OfflineLauncher) (*OfflineSession, error) {
	t := scope.target(id)
	if ctx == nil || v == nil || !v.history || v.startup == nil || launcher == nil || !t.Valid() || !canonicalParent(scope.WorkingDir) {
		return nil, ErrCheckpoint
	}
	next, err := v.startup.ReplaceWorkspaceStartup(ctx, t, credential, scope.binding)
	if err != nil {
		return nil, err
	}
	return v.attach(ctx, scope, t, credential, next, launcher.Launch)
}

// ObserveWorkspaceRestore can be called from a replacement supervisor.
// A missing transport never authorizes repeating the launch.
func (v *OfflineVault) ObserveWorkspaceRestore(ctx context.Context, scope OfflineScope, id string, credential []byte, launcher OfflineLauncher) (*OfflineSession, error) {
	target := scope.target(id)
	if ctx == nil || v == nil || v.startup == nil || !target.Valid() || launcher == nil {
		return nil, ErrCheckpoint
	}
	attempt, err := v.startup.PendingWorkspaceStartup(ctx, target, credential, scope.binding)
	if err != nil {
		return nil, err
	}
	return v.attach(ctx, scope, target, credential, attempt, launcher.Take)
}

func (v *OfflineVault) attach(ctx context.Context, scope OfflineScope, target authz.CheckpointTarget, credential []byte, attempt string, acquire func(context.Context, OfflineLaunch) (OfflineTransport, error)) (*OfflineSession, error) {
	binding, err := scope.scopeDigest()
	if err != nil || attempt == "" || !canonicalParent(scope.WorkingDir) {
		return nil, ErrCheckpoint
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	expected := OfflineLaunch{HostID: v.hostID, Target: target, AttemptID: attempt, Binding: binding}
	transport, err := acquire(ctx, expected)
	if err != nil || transport.Launch != expected || transport.Session == nil {
		if transport.Session != nil {
			_ = transport.Session.Close()
		}
		return nil, ErrStartupUnconfirmed
	}
	if err := ctx.Err(); err != nil {
		_ = transport.Session.Close()
		return nil, err
	}
	metadata, err := v.startup.ClaimWorkspaceStartup(ctx, target, credential, scope.binding, attempt)
	defer clear(metadata)
	if err != nil {
		_ = transport.Session.Close()
		return nil, err
	}
	saved, err := parseContinuation(metadata)
	if err != nil {
		_ = transport.Session.Close()
		return nil, err
	}
	session, err := v.resumeSaved(ctx, transport.Session, scope, saved)
	if err != nil {
		return nil, err
	}
	if v.followup != nil {
		session.recovered = &recoveredSession{store: v.followup, target: target, launch: attempt}
	}
	return session, nil
}
