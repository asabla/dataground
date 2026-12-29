package codex

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"testing"
	"time"

	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func TestQueuedSteeringRetiresBeforeWrite(t *testing.T) {
	for _, boundary := range []string{"completion", "interrupt"} {
		t.Run(boundary, func(t *testing.T) {
			client, native := queueFixture()
			client.sequential = true
			client.active = client
			client.pending = make(map[uint64]chan wireMessage)
			turn := &sessionTurn{Client: client}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			result := make(chan error, 1)
			client.writeMu.Lock()
			go func() { result <- turn.Steer(ctx, "Update the summary.") }()
			for {
				client.connectionMu.Lock()
				queued := len(client.pending) == 1
				client.connectionMu.Unlock()
				if queued {
					break
				}
				if ctx.Err() != nil {
					client.writeMu.Unlock()
					t.Fatal("steering did not reach the writer")
				}
				runtime.Gosched()
			}
			if boundary == "completion" {
				client.handleTurnCompleted(wireMessage{Params: json.RawMessage(`{"threadId":"thread","turn":{"id":"turn","status":"completed"}}`)})
			} else {
				client.stateMu.Lock()
				client.closeInteractionsLocked()
				client.stateMu.Unlock()
			}
			client.writeMu.Unlock()
			if err := <-result; !errors.Is(err, dgruntime.ErrClosed) {
				t.Fatal("stale steering command", err)
			}
			if len(client.pending) != 0 || client.inFlightCommands != 0 || turn.steering || native.closed.Load() {
				t.Fatal("local rejection leaked a command or closed the session")
			}
			if client.input.(*approvalWire).writes != 0 {
				t.Fatal("retired command reached transport")
			}
		})
	}
}
