package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
)

type claimProbe struct {
	WorkspaceStartupStore
	claims int
}

func (p *claimProbe) ClaimWorkspaceStartup(ctx context.Context, _ authz.CheckpointTarget, _ []byte, verify func(context.Context) ([32]byte, error), _ string) ([]byte, error) {
	p.claims++
	if _, err := verify(ctx); err != nil {
		return nil, err
	}
	return nil, authz.ErrDenied
}

func TestOfflineStartupRejectsUnconfirmedOrUnauthorizedTransport(t *testing.T) {
	for _, scenario := range []string{"unknown", "failed", "canceled", "attempt", "target", "binding", "workspace", "withdrawn"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			parent, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(parent, "workspace")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			digest, err := OfflineWorkspaceDigest(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			scope := OfflineScope{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), WorkingDir: dir, WorkspaceDigest: digest, RuntimeDigest: [32]byte{1}}
			probe := &claimProbe{}
			vault := OfflineVault{startup: probe}
			transport := &queueSession{}
			want := ErrStartupUnconfirmed
			claims := 0
			got, err := vault.attach(ctx, scope, scope.target(identity.New("cpt")), nil, "attempt", func(_ context.Context, ref OfflineLaunch) (OfflineTransport, error) {
				switch scenario {
				case "unknown":
					return OfflineTransport{}, nil
				case "failed":
					return OfflineTransport{Launch: ref, Session: transport}, errors.New("private upstream error")
				case "canceled":
					cancel()
					want = context.Canceled
				case "attempt":
					ref.AttemptID = "other"
				case "target":
					ref.Target.IsolationDomainID = identity.New("iso")
				case "binding":
					ref.Binding[0] ^= 1
				case "workspace":
					if err := os.WriteFile(filepath.Join(dir, "added"), []byte("fixture"), 0600); err != nil {
						t.Fatal(err)
					}
					want = ErrCheckpoint
					claims = 1
				case "withdrawn":
					want = authz.ErrDenied
					claims = 1
				}
				return OfflineTransport{Launch: ref, Session: transport}, nil
			})
			if got != nil || !errors.Is(err, want) || probe.claims != claims || transport.closed.Load() != (scenario != "unknown") {
				t.Fatal("unsafe attachment or leaked transport", err, probe.claims)
			}
		})
	}
}

type hostArchiveProbe struct {
	WorkspaceStartupStore
	requested bool
}

func (p *hostArchiveProbe) RecoverHostStartup(ctx context.Context, _ authz.CheckpointTarget, _ []byte, verify func(context.Context) ([32]byte, error)) ([]byte, string, error) {
	if _, err := verify(ctx); err != nil {
		return nil, "", err
	}
	p.requested = true
	return nil, "", authz.ErrDenied
}

func TestOfflineHostedRecoveryRequiresFreshScratch(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	workspace := filepath.Join(parent, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	digest, err := OfflineWorkspaceDigest(ctx, workspace)
	if err != nil {
		t.Fatal(err)
	}
	scope := OfflineScope{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), WorkingDir: workspace, WorkspaceDigest: digest, RuntimeDigest: [32]byte{1}}
	probe := &hostArchiveProbe{}
	vault := OfflineVault{startup: probe, history: true, hostID: identity.New("hst")}
	id := identity.New("cpt")
	check := func(want error, requested bool) {
		t.Helper()
		session, err := vault.RecoverOnHost(ctx, scope, id, nil, &OfflinePipeLauncher{})
		if session != nil || !errors.Is(err, want) || probe.requested != requested {
			t.Fatal("unexpected archive admission", err)
		}
	}
	// Even an identical workspace cannot be reused at the new host.
	check(ErrCheckpoint, false)
	if err := os.Remove(workspace); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(parent, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	check(ErrCheckpoint, false)
	if err := os.Remove(home); err != nil {
		t.Fatal(err)
	}
	check(authz.ErrDenied, true)
}
