package codex

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func resumeFixture() offlineThreadResponse {
	r := offlineThreadResponse{Model: offlineModel, ModelProvider: offlineProvider, CWD: "/private/workspace", ApprovalPolicy: "never", ApprovalsReviewer: "user"}
	r.Sandbox.Type = "readOnly"
	r.Sandbox.NetworkAccess = new(bool)
	r.Thread = offlineThread{ID: "thread", CWD: r.CWD, ModelProvider: offlineProvider, Ephemeral: new(bool), CLIVersion: "0.117.0", Turns: []json.RawMessage{json.RawMessage(`{"id":"one","status":"completed"}`)}}
	r.Thread.Status.Type = "idle"
	return r
}

func TestOfflineOwnerRequiresVerifiedResumeResponse(t *testing.T) {
	r := resumeFixture()
	o := OfflineProcessOwner{scope: OfflineScope{WorkingDir: r.CWD}, ref: OfflineLaunch{AttemptID: "launch"}}
	for _, scenario := range []string{"valid", "id", "network", "approval", "provider", "version", "ephemeral", "busy", "error"} {
		t.Run(scenario, func(t *testing.T) {
			response := resumeFixture()
			msg := map[string]any{"id": 1}
			switch scenario {
			case "id":
				msg["id"] = 7
			case "network":
				*response.Sandbox.NetworkAccess = true
			case "approval":
				response.ApprovalPolicy = "on-request"
			case "provider":
				response.ModelProvider = "other"
			case "version":
				response.Thread.CLIVersion = "other"
			case "ephemeral":
				*response.Thread.Ephemeral = true
			case "busy":
				response.Thread.Status.Type = "busy"
			case "error":
				msg["error"] = map[string]int{"code": 1}
			}
			msg["result"] = response
			frame, err := json.Marshal(msg)
			if err != nil {
				t.Fatal(err)
			}
			proof, ok := o.confirmResume(frame, 1)
			if ok != (scenario == "valid") || ok && proof != resumeDigest(o.ref, 1, r.Thread) {
				t.Fatal("incorrect confirmation")
			}
		})
	}
}

type resumeWire struct {
	conn    *connection
	loaded  []string
	thread  offlineThread
	methods []string
	cursor  *string
}

func (w *resumeWire) Close() error { return nil }
func (w *resumeWire) Write(data []byte) (int, error) {
	var req struct {
		ID     uint64
		Method string
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return 0, err
	}
	w.methods = append(w.methods, req.Method)
	var result any
	switch req.Method {
	case "thread/resume":
		return len(data), nil
	case "thread/loaded/list":
		result = map[string]any{"data": w.loaded, "nextCursor": w.cursor}
	case "thread/read":
		result = map[string]any{"thread": w.thread}
	default:
		return 0, errors.New("unexpected request")
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return 0, err
	}
	w.conn.connectionMu.Lock()
	reply := w.conn.pending[req.ID]
	w.conn.connectionMu.Unlock()
	reply <- wireMessage{Result: encoded}
	return len(data), nil
}

func TestOfflineResumeReadBackRequiresExactLaunchAndLiveHistory(t *testing.T) {
	for _, scenario := range []string{"lost", "history", "extra", "missing", "cursor", "wrong attempt", "wrong request", "busy", "no evidence"} {
		t.Run(scenario, func(t *testing.T) {
			r := resumeFixture()
			ref := OfflineLaunch{AttemptID: "launch"}
			proof := resumeDigest(ref, 1, r.Thread)
			wire := &resumeWire{thread: r.Thread, loaded: []string{r.Thread.ID}}
			_, transport := queueFixture()
			client := &connection{input: wire, session: transport, pending: make(map[uint64]chan wireMessage), done: make(chan struct{}), closed: make(chan struct{})}
			wire.conn = client
			session := OfflineSession{scope: OfflineScope{WorkingDir: r.CWD}, session: &Session{transport: client}}
			prior := &offlineContinuation{thread: r.Thread.ID}
			switch scenario {
			case "history":
				wire.thread.Turns = nil
			case "extra":
				wire.loaded = append(wire.loaded, "other")
			case "missing":
				wire.loaded = nil
			case "cursor":
				wire.cursor = new(string)
			case "wrong attempt":
				ref.AttemptID = "other"
			case "wrong request":
				proof = resumeDigest(ref, 2, r.Thread)
			case "busy":
				wire.thread.Status.Type = "busy"
			}
			if scenario == "lost" || scenario == "no evidence" {
				pipe := &pipeSession{ref: ref, proof: make(chan resumeProof, 1)}
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				if scenario == "lost" {
					pipe.proof <- proof
				} else {
					ctx, stop := context.WithTimeout(ctx, 50*time.Millisecond)
					defer stop()
					if _, err := session.resumeOnPipe(ctx, pipe, nil, prior); !errors.Is(err, context.DeadlineExceeded) {
						t.Fatal("missing proof accepted", err)
					}
					return
				}
				got, err := session.resumeOnPipe(ctx, pipe, nil, prior)
				if err != nil || got.ID != prior.thread || len(wire.methods) != 3 || wire.methods[0] != "thread/resume" || wire.methods[1] != "thread/loaded/list" || wire.methods[2] != "thread/read" || len(client.pending) != 0 {
					t.Fatal("unexpected reconciliation", wire.methods, err)
				}
				return
			}
			if _, err := session.observeResume(t.Context(), ref, 1, proof, prior); !errors.Is(err, ErrResumeUnconfirmed) {
				t.Fatal("unconfirmed resume accepted", err)
			}
		})
	}
}
