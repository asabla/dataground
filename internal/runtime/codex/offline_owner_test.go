package codex

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/execution"
	"github.com/asabla/dataground/internal/identity"
)

func ownerPipes(t *testing.T, ctx context.Context, owner *OfflineProcessOwner, lose bool) (*OfflinePipeLauncher, <-chan error) {
	t.Helper()
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
		return r, w
	}
	request, send := pipe()
	receive, reply := pipe()
	wait, exit := pipe()
	if lose {
		_ = reply.Close()
	}
	result := make(chan error, 1)
	go func() { result <- owner.Serve(ctx, request, reply, exit) }()
	return NewOfflinePipeLauncher(send, receive, wait), result
}

type ownerFixtureSession struct {
	*queueSession
	input  io.WriteCloser
	output io.ReadCloser
	done   chan struct{}
}

func (s *ownerFixtureSession) Input() io.WriteCloser { return s.input }
func (s *ownerFixtureSession) Output() io.ReadCloser { return s.output }
func (s *ownerFixtureSession) Errors() io.ReadCloser { return io.NopCloser(bytes.NewReader(nil)) }
func (s *ownerFixtureSession) Wait() error           { <-s.done; return nil }
func (s *ownerFixtureSession) Close() error {
	if !s.closed.Swap(true) {
		s.input.Close()
		s.output.Close()
		close(s.done)
	}
	return nil
}

func TestOfflineOwnerExclusiveTransfer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	scope := OfflineScope{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), WorkingDir: filepath.Join(t.TempDir(), "workspace"), RuntimeDigest: [32]byte{1}, WorkspaceDigest: [32]byte{2}}
	id := identity.New("cpt")
	binding, err := scope.scopeDigest()
	if err != nil {
		t.Fatal(err)
	}
	ref := OfflineLaunch{Target: scope.target(id), Binding: binding, AttemptID: identity.New("cor")}
	read, write := io.Pipe()
	native := &ownerFixtureSession{queueSession: &queueSession{}, input: write, output: read, done: make(chan struct{})}
	launches := 0
	owner, err := NewOfflineProcessOwner(scope, id, func(context.Context) (execution.RuntimeSession, error) {
		launches++
		return native, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	denied := func(launch, lose bool, attempt OfflineLaunch) {
		t.Helper()
		l, done := ownerPipes(t, ctx, owner, lose)
		transport, err := l.acquire(ctx, attempt, launch)
		if !errors.Is(err, ErrStartupUnconfirmed) || transport.Session != nil || !errors.Is(<-done, ErrStartupUnconfirmed) {
			t.Fatal("unexpected transfer", err)
		}
	}
	wrong := ref
	wrong.Binding[0] ^= 1
	denied(true, false, wrong)
	denied(false, false, ref)
	denied(true, true, ref)
	denied(true, false, ref)
	wrong = ref
	wrong.AttemptID = identity.New("cor")
	denied(false, false, wrong)
	l, done := ownerPipes(t, ctx, owner, false)
	transport, err := l.Take(ctx, ref)
	if err != nil || transport.Launch != ref {
		t.Fatal(err)
	}
	payload := []byte("{}\n{}\n")
	if _, err := transport.Session.Input().Write(payload); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(transport.Session.Output(), got); err != nil || !bytes.Equal(got, payload) {
		t.Fatal("relay failed", err)
	}
	_ = transport.Session.Close()
	if transport.Session.Wait() != nil || <-done != nil || !native.closed.Load() {
		t.Fatal("unconfirmed exit")
	}
	denied(false, false, ref)
	if launches != 1 {
		t.Fatal("duplicate launch")
	}
}

func TestOfflineOwnerRejectsIncompleteControl(t *testing.T) {
	for _, data := range [][]byte{nil, {0}, {0, 1, '{'}, {255, 255}, {0, 2, '{', '}'}} {
		if _, err := readOwnerRequest(bytes.NewReader(data)); !errors.Is(err, ErrStartupUnconfirmed) {
			t.Fatal("malformed control accepted")
		}
	}
}

func TestOfflineOwnerRetirementFencesUnusedTransport(t *testing.T) {
	ref := OfflineLaunch{AttemptID: identity.New("cor")}
	native := &queueSession{}
	owner := &OfflineProcessOwner{ref: ref, retained: native}
	got, err := owner.Retire()
	if err != nil || got != ref || !native.closed.Load() {
		t.Fatal("did not withdraw retained launch", err)
	}
	if got, err := owner.Retire(); got != (OfflineLaunch{}) || !errors.Is(err, ErrStartupUnconfirmed) {
		t.Fatal("missing process treated as stopped")
	}
	if owner.start != nil || owner.retained != nil {
		t.Fatal("retired owner can still launch or transfer")
	}
}

// RetainedLaunchForTest lets the isolated fixture identify the launch before
// its container dies. This observation alone cannot authorize recovery.
func (o *OfflineProcessOwner) RetainedLaunchForTest() (OfflineLaunch, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.start != nil || o.retained == nil {
		return OfflineLaunch{}, ErrStartupUnconfirmed
	}
	return o.ref, nil
}

func (s OfflineScope) MatchesLaunchForTest(ref OfflineLaunch) bool {
	digest, err := s.scopeDigest()
	return err == nil && digest == ref.Binding && s.target(ref.Target.CheckpointID) == ref.Target
}

func TestOfflineHostedOwnerRejectsMisdirectedLaunch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	scope := OfflineScope{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), WorkingDir: filepath.Join(t.TempDir(), "workspace"), RuntimeDigest: [32]byte{1}, WorkspaceDigest: [32]byte{2}}
	route := authz.HostRoute{Source: identity.New("hst"), Destination: identity.New("hst"), WitnessKey: [32]byte{1}}
	id := identity.New("cpt")
	launched := false
	owner, err := NewHostedProcessOwner(scope, id, route, route.Destination, func(context.Context) (execution.RuntimeSession, error) {
		launched = true
		return nil, ErrStartupUnconfirmed
	})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	digest, err := scope.scopeDigest()
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"", route.Source, identity.New("hst")} {
		ref := OfflineLaunch{Target: scope.target(id), Binding: digest, AttemptID: identity.New("cor"), HostID: host}
		pipe, done := ownerPipes(t, ctx, owner, false)
		result, err := pipe.Launch(ctx, ref)
		if !errors.Is(<-done, ErrStartupUnconfirmed) || result.Session != nil || !errors.Is(err, ErrStartupUnconfirmed) || launched {
			t.Fatal("wrong host admitted a launch", err)
		}
	}
}
