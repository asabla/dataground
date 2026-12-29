package codex_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	dgruntime "github.com/asabla/dataground/internal/runtime"
	"github.com/asabla/dataground/internal/runtime/codex"
	"github.com/asabla/dataground/internal/runtime/runtimetest"
)

func startSteeringFixture(t *testing.T, script func(*scriptServer, wireRecord)) (context.Context, *codex.Session, dgruntime.Turn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	native := newScriptedSession(t, func(server *scriptServer) {
		server.completeStart("thread", "active")
		request := server.read()
		server.requireMethod(request, "turn/steer")
		script(server, request)
	})
	session, err := codex.NewSession(native)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	turn, err := session.StartTurn(ctx, dgruntime.StartRequest{Prompt: "Start."})
	if err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, turn.Events(), "lifecycle.started")
	return ctx, session, turn
}

func TestSessionSteeringRequiresExactAcknowledgement(t *testing.T) {
	for name, response := range map[string]string{
		"missing":          `{}`,
		"wrong target":     `{"turnId":"dg-native-private-other"}`,
		"duplicate":        `{"turnId":"other","turnId":"active"}`,
		"alternate case":   `{"TurnId":"active"}`,
		"unexpected field": `{"turnId":"active","other":null}`,
		"invalid type":     `{"turnId":true}`,
		"null":             `null`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, session, turn := startSteeringFixture(t, func(server *scriptServer, request wireRecord) {
				server.respond(request.ID, json.RawMessage(response))
			})
			err := dgruntime.Steer(ctx, turn, runtimetest.SteeringText)
			if !errors.Is(err, dgruntime.ErrProtocol) || strings.Contains(err.Error(), runtimetest.NativeCanary) {
				t.Fatal("unsafe or successful steering result")
			}
			if !errors.Is(turn.Wait(ctx), dgruntime.ErrProtocol) {
				t.Fatal("ambiguous response left the turn usable")
			}
			if _, err := session.StartTurn(ctx, dgruntime.StartRequest{Prompt: "Retry."}); !errors.Is(err, dgruntime.ErrProtocol) {
				t.Fatal("accepted a turn after losing target identity")
			}
		})
	}
}

func TestSessionSteeringBlocksOverlapAndFencesHandoff(t *testing.T) {
	received := make(chan struct{})
	complete := make(chan struct{})
	ack := make(chan struct{})
	finish := sync.OnceFunc(func() { close(complete) })
	acknowledge := sync.OnceFunc(func() { close(ack) })
	defer finish()
	defer acknowledge()
	ctx, session, turn := startSteeringFixture(t, func(server *scriptServer, request wireRecord) {
		close(received)
		<-complete
		server.notify("turn/completed", map[string]any{"threadId": "thread", "turn": map[string]string{"id": "active", "status": "completed"}})
		<-ack
		server.respond(request.ID, map[string]string{"turnId": "active"})
	})
	result := make(chan error, 1)
	go func() { result <- dgruntime.Steer(ctx, turn, "First.") }()
	select {
	case <-received:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := dgruntime.Steer(ctx, turn, "Second."); !errors.Is(err, dgruntime.ErrSteeringPending) {
		t.Fatal("overlapping command admitted", err)
	}
	finish()
	waitForEvent(t, turn.Events(), "lifecycle.succeeded")
	if err := turn.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := session.StartTurn(ctx, dgruntime.StartRequest{Prompt: "Next."}); !errors.Is(err, dgruntime.ErrConcurrentTurn) {
		t.Fatal("session changed turns before acknowledgement", err)
	}
	acknowledge()
	if err := <-result; err != nil {
		t.Fatal("acknowledged input lost its original target", err)
	}
}

func TestSessionSteeringLostAcknowledgementStopsSession(t *testing.T) {
	received := make(chan struct{})
	ctx, session, turn := startSteeringFixture(t, func(_ *scriptServer, _ wireRecord) { close(received) })
	command, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- dgruntime.Steer(command, turn, "Partial.") }()
	select {
	case <-received:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal("lost caller cancellation", err)
	}
	if !errors.Is(turn.Wait(ctx), dgruntime.ErrProtocol) {
		t.Fatal("lost acknowledgement left the turn usable")
	}
	if _, err := session.StartTurn(ctx, dgruntime.StartRequest{Prompt: "Next."}); !errors.Is(err, dgruntime.ErrProtocol) {
		t.Fatal("session admitted work after ambiguous delivery")
	}
}

func TestInvocationTurnDoesNotExposeSteering(t *testing.T) {
	native := newScriptedSession(t, func(server *scriptServer) { server.completeStart("thread", "active") })
	client, err := codex.New(native)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	turn, err := client.Start(ctx, dgruntime.StartRequest{Prompt: "Start."})
	if err != nil {
		t.Fatal(err)
	}
	if err := dgruntime.Steer(ctx, turn, "Follow up."); !errors.Is(err, dgruntime.ErrSteeringUnsupported) {
		t.Fatal("ordinary invocation acquired steering authority")
	}
}

func TestSessionSteeringRejectionKeepsInterruptAuthority(t *testing.T) {
	ctx, _, turn := startSteeringFixture(t, func(server *scriptServer, request wireRecord) {
		server.write(map[string]any{"id": request.ID, "error": map[string]any{
			"code": -32602, "message": runtimetest.NativeCanary + "private details",
		}})
		interrupt := server.read()
		server.requireMethod(interrupt, "turn/interrupt")
		server.respond(interrupt.ID, map[string]any{})
		server.notify("turn/completed", map[string]any{"threadId": "thread", "turn": map[string]string{"id": "active", "status": "interrupted"}})
	})
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if err := turn.Interrupt(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled interrupt reached the turn", err)
	}
	err := dgruntime.Steer(ctx, turn, runtimetest.SteeringText)
	if err == nil || strings.Contains(err.Error(), runtimetest.NativeCanary) {
		t.Fatal("native rejection was lost or leaked details")
	}
	if err := turn.Interrupt(ctx); err != nil {
		t.Fatal("could not interrupt after rejection", err)
	}
	if !errors.Is(turn.Wait(ctx), dgruntime.ErrTurnInterrupted) {
		t.Fatal("lost native interruption")
	}
}
