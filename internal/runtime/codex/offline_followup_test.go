package codex

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

type followupProbe struct {
	permit       dgruntime.FollowupPermit
	reservations int
}

func (*followupProbe) InvocationRecoveryBound() bool { return true }
func (p *followupProbe) ReserveFollowup(context.Context, authz.FollowupTarget, string, []byte, func(context.Context) ([32]byte, error)) (dgruntime.FollowupPermit, error) {
	p.reservations++
	return p.permit, nil
}

type followupWire struct {
	conn        *connection
	lostStart   bool
	interrupted chan struct{}
}

func (*followupWire) Close() error { return nil }
func (w *followupWire) Write(data []byte) (int, error) {
	var request struct {
		ID     uint64
		Method string
	}
	if err := json.Unmarshal(data, &request); err != nil {
		return 0, err
	}
	w.conn.connectionMu.Lock()
	reply := w.conn.pending[request.ID]
	w.conn.connectionMu.Unlock()
	switch request.Method {
	case "turn/start":
		if w.lostStart {
			w.conn.fail(dgruntime.ErrClosed)
		} else {
			reply <- wireMessage{Result: json.RawMessage(`{"turn":{"id":"turn"}}`)}
		}
	case "turn/interrupt":
		reply <- wireMessage{Result: json.RawMessage(`{}`)}
		close(w.interrupted)
	default:
		return 0, errors.New("unexpected request")
	}
	return len(data), nil
}

func followupFixture(probe *followupProbe, lostStart bool) (OfflineSession, *Client, *followupWire) {
	client, _ := queueFixture()
	wire := &followupWire{conn: client.connection, lostStart: lostStart, interrupted: make(chan struct{})}
	client.input = wire
	client.sequential = true
	client.pending = make(map[uint64]chan wireMessage)
	client.active = client
	client.turnID = ""
	scope := OfflineScope{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), WorkingDir: "/fixture"}
	options := dgruntime.StartRequest{WorkingDir: scope.WorkingDir, Model: offlineModel, ApprovalMode: dgruntime.ApprovalLocked, SandboxMode: dgruntime.SandboxReadOnly, QuestionMode: dgruntime.QuestionDisabled}
	s := OfflineSession{scope: scope, session: &Session{transport: client.connection, prepared: true, options: options}, recovered: &recoveredSession{store: probe, target: scope.target(identity.New("cpt")), launch: "attempt"}}
	return s, client, wire
}

func TestOfflineFollowupRequiresTerminalEvidence(t *testing.T) {
	lostReceipt := errors.New("outcome write failed")
	for _, tc := range []struct {
		name, status string
		want         error
	}{
		{"completed", "completed", nil},
		{"receipt loss", "completed", lostReceipt},
		{"native failure", "failed", dgruntime.ErrTurnFailed},
		{"cancel run", "interrupted", dgruntime.ErrTurnInterrupted},
		{"interrupt ack alone", "", dgruntime.ErrClosed},
		{"lost start", "", dgruntime.ErrClosed},
		{"expired", "", ErrCheckpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			run, cancel := context.WithCancel(ctx)
			defer cancel()
			var recorded []string
			probe := &followupProbe{permit: dgruntime.FollowupPermit{Deadline: time.Now().Add(time.Minute), Record: func(record context.Context, status string) error {
				recorded = append(recorded, status)
				if tc.name == "receipt loss" {
					return lostReceipt
				}
				return record.Err()
			}}}
			if tc.name == "expired" {
				probe.permit.Deadline = time.Now().Add(-time.Second)
			}
			s, client, wire := followupFixture(probe, tc.name == "lost start")
			defer s.Close()
			id := identity.New("trn")
			copySession := s
			turn, err := s.StartFollowup(run, id, "synthetic", nil)
			if retry, err := copySession.StartFollowup(ctx, id, "synthetic", nil); retry != nil || !errors.Is(err, ErrCheckpoint) || probe.reservations != 1 {
				t.Fatal("repeated reservation", err)
			}
			if tc.name == "lost start" || tc.name == "expired" {
				if turn != nil || !errors.Is(err, tc.want) || len(recorded) != 0 {
					t.Fatal("invalid start outcome", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			canceled, abandon := context.WithCancel(ctx)
			abandon()
			if err := turn.Wait(canceled); !errors.Is(err, context.Canceled) {
				t.Fatal("canceled wait", err)
			}
			switch tc.name {
			case "cancel run":
				cancel()
				select {
				case <-wire.interrupted:
				case <-ctx.Done():
					t.Fatal("no interrupt")
				}
			case "interrupt ack alone":
				if err := turn.Interrupt(ctx); err != nil {
					t.Fatal(err)
				}
				if err := turn.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if tc.status != "" {
				client.handleNotification(wireMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"thread","turn":{"id":"turn","status":"` + tc.status + `"}}`)})
			}
			for range 2 {
				if err := turn.Wait(ctx); !errors.Is(err, tc.want) {
					t.Fatal("terminal observation", err)
				}
			}
			var expected []string
			if tc.status != "" {
				expected = []string{tc.status}
			}
			if !slices.Equal(recorded, expected) {
				t.Fatal("unexpected receipt", recorded)
			}
			if s.recovered.completed.Load() != (tc.want == nil) {
				t.Fatal("wrong checkpoint eligibility")
			}
			if tc.want != nil {
				if _, err := s.Checkpoint(ctx); !errors.Is(err, ErrCheckpoint) {
					t.Fatal("checkpoint without durable completion", err)
				}
			}
		})
	}
}

func TestOfflineFollowupArchiveCannotResume(t *testing.T) {
	ctx := t.Context()
	s, _, _ := followupFixture(&followupProbe{}, false)
	defer s.Close()
	state := &offlineContinuation{scope: s.scope, thread: "thread", history: [32]byte{1}, turns: 2, archiveOnly: true}
	checkpoint := OfflineCheckpoint{state: state}
	if session, err := ResumeOfflineSession(ctx, &queueSession{}, s.scope, checkpoint); session != nil || !errors.Is(err, ErrCheckpoint) || state.claim.Load() != nil {
		t.Fatal("direct resume of terminal archive", err)
	}
	metadata := state.metadata()
	if !metadata.ArchiveOnly || metadata.Thread != "" {
		t.Fatal("archive retains a resume handle")
	}
	for _, thread := range []string{"", "thread"} {
		metadata.Thread = thread
		data, err := json.Marshal(metadata)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseContinuation(data); !errors.Is(err, ErrCheckpoint) {
			t.Fatal("resumable terminal archive", err)
		}
	}
}
