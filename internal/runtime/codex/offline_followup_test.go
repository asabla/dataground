package codex

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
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
			probe := &followupProbe{permit: dgruntime.FollowupPermit{Deadline: time.Now().Add(time.Minute),
				Renew: func(context.Context) (time.Time, error) { return time.Now().Add(time.Minute), nil },
				Check: func(ctx context.Context) error { return ctx.Err() },
				Record: func(record context.Context, status string) error {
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

func TestOfflineFollowupSupervision(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		elapsed      time.Duration
		want         error
	}{
		{"extended", "completed", 8 * time.Second, nil},
		{"revoked", "interrupted", time.Second, authz.ErrDenied},
		{"late completion", "completed", time.Second, authz.ErrDenied},
		{"expired reply", "interrupted", time.Second, context.DeadlineExceeded},
		{"stalled", "interrupted", 2 * time.Second, context.DeadlineExceeded},
		{"no terminal", "", time.Second, authz.ErrDenied},
		{"final denial", "completed", 0, authz.ErrDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var renewals, checks int
				var receipts []string
				release := make(chan struct{})
				probe := &followupProbe{permit: dgruntime.FollowupPermit{
					Deadline: start.Add(2 * time.Second),
					Renew: func(ctx context.Context) (time.Time, error) {
						renewals++
						switch tc.name {
						case "stalled":
							// Even a callback ignoring cancellation cannot revive this turn.
							<-release
							return time.Now().Add(time.Minute), nil
						case "expired reply":
							return time.Now(), nil
						case "extended":
							return time.Now().Add(30 * time.Second), ctx.Err()
						default:
							return time.Time{}, authz.ErrDenied
						}
					},
					Check: func(ctx context.Context) error {
						checks++
						if tc.name == "final denial" {
							return authz.ErrDenied
						}
						return ctx.Err()
					},
					Record: func(ctx context.Context, status string) error {
						receipts = append(receipts, status)
						return ctx.Err()
					},
				}}
				s, client, wire := followupFixture(probe, false)
				defer s.Close()
				turn, err := s.StartFollowup(t.Context(), identity.New("trn"), "synthetic", nil)
				if err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				time.Sleep(tc.elapsed)
				synctest.Wait()
				interrupted := tc.want != nil && tc.name != "final denial"
				select {
				case <-wire.interrupted:
					if !interrupted {
						t.Fatal("unexpected interrupt")
					}
				default:
					if interrupted {
						t.Fatal("still running without authority")
					}
				}
				close(release)
				if tc.status != "" {
					client.handleNotification(wireMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"thread","turn":{"id":"turn","status":"` + tc.status + `"}}`)})
				}
				result := turn.Wait(t.Context())
				if !errors.Is(result, tc.want) || errors.Is(result, dgruntime.ErrTurnInterrupted) != (tc.status == "interrupted") {
					t.Fatal("wrong observed outcome", result)
				}
				synctest.Wait()
				if tc.status == "" {
					if len(receipts) != 0 || !errors.Is(result, context.DeadlineExceeded) {
						t.Fatal("inferred outcome", receipts, result)
					}
				} else if !slices.Equal(receipts, []string{tc.status}) {
					t.Fatal("wrong receipt", receipts)
				}
				if s.recovered.completed.Load() != (tc.want == nil) {
					t.Fatal("wrong archive authority")
				}
				if interrupted && (renewals != 1 || checks != 0) || !interrupted && checks != 1 {
					t.Fatal("wrong authority checks", renewals, checks)
				}
				if tc.name == "extended" && renewals != 2 {
					t.Fatal("did not supervise beyond original expiry", renewals)
				}
			})
		})
	}
}
