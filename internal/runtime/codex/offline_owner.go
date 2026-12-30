package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"sync"
	"sync/atomic"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/execution"
)

// OfflineProcessOwner lives outside the replaceable supervisor. Give it one
// trusted launch function and one scope. Serve processes one inherited pipe
// pair at a time. No named address or native endpoint is exposed.
type OfflineProcessOwner struct {
	mu       sync.Mutex
	scope    OfflineScope
	hostID   string
	route    authz.HostRoute
	observer *followupObserver
	target   authz.CheckpointTarget
	binding  [32]byte
	start    func(context.Context) (execution.RuntimeSession, error)
	ref      OfflineLaunch
	retained execution.RuntimeSession
}

func NewOfflineProcessOwner(scope OfflineScope, id string, start func(context.Context) (execution.RuntimeSession, error)) (*OfflineProcessOwner, error) {
	binding, err := scope.scopeDigest()
	if err != nil || !scope.target(id).Valid() || start == nil {
		return nil, ErrCheckpoint
	}
	return &OfflineProcessOwner{scope: scope, target: scope.target(id), binding: binding, start: start}, nil
}

// NewHostedProcessOwner binds the trusted launch endpoint to one host
// incarnation. The control request cannot select a different local host.
func NewHostedProcessOwner(scope OfflineScope, id string, route authz.HostRoute, localHost string, start func(context.Context) (execution.RuntimeSession, error)) (*OfflineProcessOwner, error) {
	if !route.Valid() || (localHost != route.Source && localHost != route.Destination) {
		return nil, ErrCheckpoint
	}
	owner, err := NewOfflineProcessOwner(scope, id, start)
	if err != nil {
		return nil, err
	}
	owner.hostID = localHost
	owner.route = route
	return owner, nil
}

// Close releases any unclaimed process after Serve has returned.
func (o *OfflineProcessOwner) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.start = nil
	if o.retained == nil {
		return nil
	}
	session := o.retained
	o.retained = nil
	return session.Close()
}

// Retire permanently withdraws a retained launch. A trusted supervisor
// must independently join the native process before using this identity
// as evidence. Closing a transport alone does not establish process exit.
func (o *OfflineProcessOwner) Retire() (OfflineLaunch, error) {
	if !o.mu.TryLock() {
		return OfflineLaunch{}, ErrStartupUnconfirmed
	}
	defer o.mu.Unlock()
	if o.retained == nil || o.start != nil {
		return OfflineLaunch{}, ErrStartupUnconfirmed
	}
	session := o.retained
	o.retained = nil
	if err := session.Close(); err != nil {
		return OfflineLaunch{}, ErrStartupUnconfirmed
	}
	return o.ref, nil
}

type ownerRequest struct {
	Action string
	Ref    OfflineLaunch
}

func readOwnerRequest(r io.Reader) (ownerRequest, error) {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return ownerRequest{}, ErrStartupUnconfirmed
	}
	n := binary.BigEndian.Uint16(size[:])
	if n == 0 || n > 1024 {
		return ownerRequest{}, ErrStartupUnconfirmed
	}
	data := make([]byte, n)
	var req ownerRequest
	if _, err := io.ReadFull(r, data); err != nil || json.Unmarshal(data, &req) != nil {
		return ownerRequest{}, ErrStartupUnconfirmed
	}
	canonical, err := json.Marshal(req)
	if err != nil || !bytes.Equal(canonical, data) {
		return ownerRequest{}, ErrStartupUnconfirmed
	}
	return req, nil
}

// Serve owns all three pipe ends. Its context belongs to the owner, so losing
// the requesting supervisor before Take cannot cancel the retained process.
func (o *OfflineProcessOwner) Serve(ctx context.Context, in, out, exit *os.File) error {
	defer in.Close()
	defer out.Close()
	defer exit.Close()
	if !o.mu.TryLock() {
		return ErrStartupUnconfirmed
	}
	defer o.mu.Unlock()
	stop := context.AfterFunc(ctx, func() { in.Close(); out.Close() })
	defer stop()
	req, err := readOwnerRequest(in)
	if err != nil || ctx.Err() != nil || req.Ref.HostID != o.hostID || req.Ref.Target != o.target || req.Ref.Binding != o.binding || req.Ref.AttemptID == "" {
		return ErrStartupUnconfirmed
	}
	if req.Action == "launch" {
		if o.start == nil {
			return ErrStartupUnconfirmed
		}
		start := o.start
		o.start = nil
		session, err := start(ctx)
		if err != nil || session == nil {
			if session != nil {
				_ = session.Close()
			}
			return ErrStartupUnconfirmed
		}
		o.ref, o.retained = req.Ref, session
		if _, err := out.Write([]byte{1}); err != nil {
			return ErrStartupUnconfirmed
		}
		req, err = readOwnerRequest(in)
		if err != nil {
			return ErrStartupUnconfirmed
		}
	}
	if req.Action != "take" || req.Ref != o.ref || o.retained == nil || ctx.Err() != nil {
		return ErrStartupUnconfirmed
	}
	// From here even a lost reply is terminal. A supervisor could have sent
	// native bytes before disappearing, so no other caller may attach.
	session := o.retained
	o.retained = nil
	if _, err := out.Write([]byte{1}); err != nil {
		_ = session.Close()
		return ErrStartupUnconfirmed
	}
	relayErr := o.relayOffline(ctx, session, in, out, exit)
	_, err = exit.Write([]byte{exitConfirmed})
	if relayErr != nil {
		return relayErr
	}
	return err
}

func (o *OfflineProcessOwner) relayOffline(ctx context.Context, session execution.RuntimeSession, in, out, exit *os.File) error {
	var resumeID atomic.Uint64
	var workers sync.WaitGroup
	finished := make(chan struct{}, 3)
	var requestErr, responseErr error
	// A pipe read may split or coalesce JSONL frames. Keep the native
	// writer's one-request-per-write contract across the process boundary.
	workers.Go(func() {
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 64<<10), maxFrameBytes+1)
		for scanner.Scan() {
			if o.observer != nil && !o.observer.sent(scanner.Bytes()) {
				requestErr = ErrCheckpoint
				break
			}
			if resumeID.Load() == 0 {
				var request struct {
					Method string
					ID     json.RawMessage
				}
				if json.Unmarshal(scanner.Bytes(), &request) == nil && request.Method == "thread/resume" {
					id, ok := numericID(request.ID)
					if !ok {
						break
					}
					resumeID.Store(id)
				}
			}
			frame := append(scanner.Bytes(), '\n')
			if n, err := session.Input().Write(frame); err != nil || n != len(frame) {
				break
			}
		}
		finished <- struct{}{}
	})
	workers.Go(func() {
		responseErr = o.forwardResponses(ctx, session.Output(), out, exit, &resumeID)
		finished <- struct{}{}
	})
	workers.Go(func() { _, _ = io.Copy(io.Discard, session.Errors()) })
	workers.Go(func() { _ = session.Wait(); finished <- struct{}{} })
	select {
	case <-ctx.Done():
	case <-finished:
	}
	_ = in.Close()
	_ = out.Close()
	_ = session.Close()
	workers.Wait()
	if o.observer != nil {
		o.observer.finish()
	}
	if requestErr != nil {
		return requestErr
	}
	return responseErr
}

// OfflinePipeLauncher belongs to one supervisor. The control exchange ends
// before native traffic starts. The third pipe carries scoped resume evidence and exit confirmation.
type OfflinePipeLauncher struct {
	input, output, exit *os.File
	once                sync.Once
}

func NewOfflinePipeLauncher(input, output, exit *os.File) *OfflinePipeLauncher {
	return &OfflinePipeLauncher{input: input, output: output, exit: exit}
}

func (l *OfflinePipeLauncher) Launch(ctx context.Context, ref OfflineLaunch) (OfflineTransport, error) {
	return l.acquire(ctx, ref, true)
}
func (l *OfflinePipeLauncher) Take(ctx context.Context, ref OfflineLaunch) (OfflineTransport, error) {
	return l.acquire(ctx, ref, false)
}

func (l *OfflinePipeLauncher) acquire(ctx context.Context, ref OfflineLaunch, start bool) (OfflineTransport, error) {
	claimed := false
	l.once.Do(func() { claimed = true })
	if !claimed {
		return OfflineTransport{}, ErrStartupUnconfirmed
	}
	session := &pipeSession{OfflinePipeLauncher: l, done: make(chan struct{}), proof: make(chan resumeProof, 1), ref: ref}
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	ready := ctx.Err() == nil
	if ready && start {
		ready = l.exchange("launch", ref)
	}
	if ready && ctx.Err() == nil {
		ready = l.exchange("take", ref)
	}
	if !stop() || !ready || ctx.Err() != nil {
		_ = session.Close()
		_ = l.exit.Close()
		return OfflineTransport{}, ErrStartupUnconfirmed
	}
	go session.awaitExit()
	return OfflineTransport{Launch: ref, Session: session}, nil
}

func (l *OfflinePipeLauncher) exchange(action string, ref OfflineLaunch) bool {
	data, err := json.Marshal(ownerRequest{Action: action, Ref: ref})
	if err != nil || len(data) > 1024 {
		return false
	}
	frame := binary.BigEndian.AppendUint16(nil, uint16(len(data)))
	if _, err := l.input.Write(append(frame, data...)); err != nil {
		return false
	}
	var ack [1]byte
	_, err = io.ReadFull(l.output, ack[:])
	return err == nil && ack[0] == 1
}

type pipeSession struct {
	*OfflinePipeLauncher
	done    chan struct{}
	waitErr error
	proof   chan resumeProof
	ref     OfflineLaunch
}

func (s *pipeSession) Input() io.WriteCloser { return s.input }
func (s *pipeSession) Output() io.ReadCloser { return s.output }
func (s *pipeSession) Errors() io.ReadCloser { return io.NopCloser(bytes.NewReader(nil)) }
func (s *pipeSession) Close() error {
	_ = s.input.Close()
	_ = s.output.Close()
	return nil
}
func (s *pipeSession) Wait() error {
	<-s.done
	return s.waitErr
}
func (s *pipeSession) awaitExit() {
	defer close(s.done)
	defer s.exit.Close()
	var tag [1]byte
	if _, err := io.ReadFull(s.exit, tag[:]); err != nil {
		s.waitErr = ErrStartupUnconfirmed
		return
	}
	if tag[0] == resumeConfirmed {
		var proof resumeProof
		if _, err := io.ReadFull(s.exit, proof[:]); err != nil {
			s.waitErr = ErrStartupUnconfirmed
			return
		}
		s.proof <- proof
		if _, err := io.ReadFull(s.exit, tag[:]); err != nil {
			s.waitErr = ErrStartupUnconfirmed
			return
		}
	}
	if tag[0] != exitConfirmed {
		s.waitErr = ErrStartupUnconfirmed
	}
}
