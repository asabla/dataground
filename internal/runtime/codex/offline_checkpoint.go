package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync/atomic"

	"github.com/asabla/dataground/internal/execution"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

// OfflineScope pins the supervisor's fixture workspace and exact runtime.
// The caller owns an isolated, disposable CODEX_HOME and offline transport.
type OfflineScope struct {
	IsolationDomainID string
	SessionID         string
	WorkingDir        string
	WorkspaceDigest   [32]byte
	RuntimeDigest     [32]byte
}

const offlineProvider = "dataground_session_fixture"
const offlineModel = "gpt-5.4"

var ErrCheckpoint = errors.New("offline native checkpoint is unavailable")

// OfflineCheckpoint is an in-memory, single-use continuation. The native
// process owns the transcript. Copies share the same consumption guard.
type OfflineCheckpoint struct{ state *offlineContinuation }

type offlineContinuation struct {
	scope       OfflineScope
	thread      string
	rollout     string
	history     [32]byte
	turns       int
	claim       atomic.Pointer[checkpointClaim]
	archiveOnly bool
}

// Prevent silent persistence of an unusable empty checkpoint.
func (OfflineCheckpoint) MarshalJSON() ([]byte, error) { return nil, ErrCheckpoint }

func (OfflineCheckpoint) String() string   { return "[offline checkpoint]" }
func (OfflineCheckpoint) GoString() string { return "[offline checkpoint]" }

type offlineProcess struct {
	execution.RuntimeSession
	exited      chan struct{}
	unconfirmed bool
}

func (p *offlineProcess) Wait() error {
	defer close(p.exited)
	err := p.RuntimeSession.Wait()
	p.unconfirmed = errors.Is(err, ErrStartupUnconfirmed)
	return err
}

// OfflineSession is restricted to synthetic read-only fixture workloads.
// Ordinary Session and invocation clients always use ephemeral threads.
type OfflineSession struct {
	session   *Session
	scope     OfflineScope
	process   *offlineProcess
	prior     *offlineContinuation
	recovered *recoveredSession
}

func NewOfflineSession(ctx context.Context, transport execution.RuntimeSession, scope OfflineScope) (*OfflineSession, error) {
	return openOfflineSession(ctx, transport, scope, nil)
}

func ResumeOfflineSession(ctx context.Context, transport execution.RuntimeSession, scope OfflineScope, checkpoint OfflineCheckpoint) (*OfflineSession, error) {
	if checkpoint.state == nil || checkpoint.state.archiveOnly || checkpoint.state.scope != scope {
		return nil, ErrCheckpoint
	}
	return openOfflineSession(ctx, transport, scope, checkpoint.state)
}

func openOfflineSession(ctx context.Context, transport execution.RuntimeSession, scope OfflineScope, prior *offlineContinuation) (*OfflineSession, error) {
	if ctx == nil || transport == nil || scope.IsolationDomainID == "" || scope.SessionID == "" ||
		!validWorkingDirectory(scope.WorkingDir) || scope.RuntimeDigest == ([32]byte{}) || scope.WorkspaceDigest == ([32]byte{}) {
		return nil, ErrCheckpoint
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if prior != nil && !prior.claim.CompareAndSwap(nil, &checkpointClaim{}) {
		return nil, ErrCheckpoint
	}
	process := &offlineProcess{RuntimeSession: transport, exited: make(chan struct{})}
	session, err := NewSession(process)
	if err != nil {
		return nil, err
	}
	session.prepared = true
	session.options = dgruntime.StartRequest{WorkingDir: scope.WorkingDir, Model: offlineModel, ApprovalMode: dgruntime.ApprovalLocked, SandboxMode: dgruntime.SandboxReadOnly, QuestionMode: dgruntime.QuestionDisabled}
	offline := &OfflineSession{session: session, scope: scope, process: process, prior: prior}
	if err := offline.openThread(ctx, prior); err != nil {
		_ = session.Close()
		return nil, err
	}
	return offline, nil
}

type offlineThread struct {
	Path          string
	ID            string
	Ephemeral     *bool
	CWD           string
	ModelProvider string
	CLIVersion    string
	Status        struct{ Type string }
	Turns         []json.RawMessage
}

func (t offlineThread) matches(scope OfflineScope) bool {
	return t.ID != "" && len(t.ID) <= 256 && t.Ephemeral != nil && !*t.Ephemeral &&
		t.CWD == scope.WorkingDir && t.ModelProvider == offlineProvider &&
		t.CLIVersion == "0.117.0" && t.Status.Type == "idle"
}

type offlineThreadResponse struct {
	Model, ModelProvider, CWD, ApprovalPolicy, ApprovalsReviewer string
	Sandbox                                                      struct {
		Type          string
		NetworkAccess *bool
	}
	Thread offlineThread
}

func (r offlineThreadResponse) valid(scope OfflineScope) bool {
	return r.Model == offlineModel && r.ModelProvider == offlineProvider && r.CWD == scope.WorkingDir &&
		r.ApprovalPolicy == "never" && r.ApprovalsReviewer == "user" && r.Sandbox.Type == "readOnly" &&
		r.Sandbox.NetworkAccess != nil && !*r.Sandbox.NetworkAccess && r.Thread.matches(scope)
}

func (s *OfflineSession) openThread(ctx context.Context, prior *offlineContinuation) error {
	session := s.session
	client := session.transport.active
	if err := client.claimStandaloneTurn(session.options); err != nil {
		return err
	}
	if err := client.initialize(ctx, dgruntime.QuestionDisabled); err != nil {
		return err
	}
	method := "thread/start"
	params := map[string]any{
		"model": offlineModel, "modelProvider": offlineProvider, "cwd": s.scope.WorkingDir,
		"approvalPolicy": "never", "approvalsReviewer": "user", "sandbox": dgruntime.SandboxReadOnly,
		"config": map[string]any{"features": map[string]bool{"default_mode_request_user_input": false}},
	}
	if prior == nil {
		params["ephemeral"] = false
	} else {
		method = "thread/resume"
		params["threadId"] = prior.thread
	}
	thread, err := s.requestThread(ctx, method, params, prior)
	if err != nil {
		return err
	}
	if prior == nil {
		if len(thread.Turns) != 0 {
			return ErrCheckpoint
		}
	} else {
		if thread.ID != prior.thread || len(thread.Turns) != prior.turns || historyDigest(thread.Turns) != prior.history {
			return ErrCheckpoint
		}
		ids, err := completedIDs(thread.Turns)
		if err != nil {
			return err
		}
		client.connectionMu.Lock()
		for _, id := range ids {
			client.retiredTurns[id] = struct{}{}
		}
		client.connectionMu.Unlock()
		session.turns = prior.turns
	}
	client.stateMu.Lock()
	client.threadID, client.workingDir = thread.ID, s.scope.WorkingDir
	client.sessionIndex = session.turns
	client.stateMu.Unlock()
	return nil
}

// StartTurn is always explicit. Opening a checkpoint never replays input.
func (s *OfflineSession) StartTurn(ctx context.Context, request dgruntime.StartRequest) (dgruntime.Turn, error) {
	if s.recovered != nil {
		return nil, ErrCheckpoint
	}
	return s.session.StartTurn(ctx, request)
}

func (s *OfflineSession) Close() error { return s.session.Close() }

func historyDigest(turns []json.RawMessage) [32]byte {
	// A literal NUL cannot occur inside a valid JSON frame.
	h := sha256.New()
	for _, turn := range turns {
		h.Write(turn)
		h.Write([]byte{0})
	}
	return [32]byte(h.Sum(nil))
}

func completedIDs(turns []json.RawMessage) ([]string, error) {
	ids := make([]string, 0, len(turns))
	seen := make(map[string]bool)
	for _, raw := range turns {
		var t struct{ ID, Status string }
		if json.Unmarshal(raw, &t) != nil || t.ID == "" || len(t.ID) > 256 || seen[t.ID] || t.Status != "completed" {
			return nil, ErrCheckpoint
		}
		seen[t.ID] = true
		ids = append(ids, t.ID)
	}
	return ids, nil
}

// Checkpoint verifies the native history before destroying the old transport.
// It returns authority only after the original app-server process has exited.
func (s *OfflineSession) Checkpoint(ctx context.Context) (OfflineCheckpoint, error) {
	if s.recovered != nil && !s.recovered.completed.Load() {
		return OfflineCheckpoint{}, ErrCheckpoint
	}
	session := s.session
	if !session.mu.TryLock() {
		return OfflineCheckpoint{}, dgruntime.ErrConcurrentTurn
	}
	defer session.mu.Unlock()
	current := session.current
	if current == nil || session.turns >= maximumSessionTurns {
		return OfflineCheckpoint{}, ErrCheckpoint
	}
	if err := current.readyForHandoff(); err != nil {
		return OfflineCheckpoint{}, err
	}
	if err := current.Wait(ctx); err != nil {
		return OfflineCheckpoint{}, err
	}
	if err := ctx.Err(); err != nil {
		return OfflineCheckpoint{}, err
	}
	current.stateMu.Lock()
	threadID, turnID := current.threadID, current.turnID
	current.stateMu.Unlock()
	var response struct{ Thread offlineThread }
	if err := current.request(ctx, "thread/read", map[string]any{"threadId": threadID, "includeTurns": true}, &response); err != nil {
		return OfflineCheckpoint{}, err
	}
	thread := response.Thread
	if !thread.matches(s.scope) || thread.ID != threadID || len(thread.Turns) != session.turns {
		return OfflineCheckpoint{}, ErrCheckpoint
	}
	if s.prior != nil && (s.prior.turns >= len(thread.Turns) || historyDigest(thread.Turns[:s.prior.turns]) != s.prior.history) {
		return OfflineCheckpoint{}, ErrCheckpoint
	}
	ids, err := completedIDs(thread.Turns)
	if err != nil || len(ids) == 0 || ids[len(ids)-1] != turnID {
		return OfflineCheckpoint{}, ErrCheckpoint
	}
	for _, id := range ids[:len(ids)-1] {
		if !current.retiredTurn(id) {
			return OfflineCheckpoint{}, ErrCheckpoint
		}
	}
	if err := s.Close(); err != nil {
		return OfflineCheckpoint{}, err
	}
	select {
	case <-ctx.Done():
		return OfflineCheckpoint{}, ctx.Err()
	case <-s.process.exited:
		if s.process.unconfirmed {
			return OfflineCheckpoint{}, ErrCheckpoint
		}
	}
	return OfflineCheckpoint{state: &offlineContinuation{scope: s.scope, thread: threadID, rollout: thread.Path, turns: session.turns, history: historyDigest(thread.Turns), archiveOnly: s.recovered != nil}}, nil
}
