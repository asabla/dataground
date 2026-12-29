package runtimetest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/asabla/dataground/internal/domain"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

// SteeringText must reach the native turn unchanged, including whitespace.
const SteeringText = "  Focus on the summary — keep it brief.\n"

// SequentialSessionFixture exercises an adapter configuration that reports
// cumulative session usage. The first turn starts and waits for FinishFirst,
// which must be safe to repeat and must also unblock teardown on failure. The
// second turn starts, reports usage, then completes only after an interrupt.
// Verify checks that both starts reused one native session and that only the
// second turn received an interrupt. With Steering enabled, verify exactly
// one SteeringText command on the second turn before its interrupt.
type SequentialSessionFixture struct {
	Adapter     dgruntime.SessionAdapter
	Steering    bool
	FinishFirst func()
	Verify      func(context.Context) error
}

// RunSequentialSession checks the optional normalized session contract. The
// fixture owns native frames and never supplies expected normalized events.
func RunSequentialSession(t *testing.T, fixture SequentialSessionFixture) {
	t.Helper()
	if fixture.Adapter == nil || fixture.FinishFirst == nil || fixture.Verify == nil {
		t.Fatal("sequential session fixture is incomplete")
	}
	t.Cleanup(func() {
		fixture.FinishFirst()
		_ = fixture.Adapter.Close()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request := dgruntime.StartRequest{
		Prompt:       "First session turn.",
		WorkingDir:   "/workspace",
		ApprovalMode: dgruntime.ApprovalLocked,
		SandboxMode:  dgruntime.SandboxReadOnly,
		QuestionMode: dgruntime.QuestionDisabled,
	}

	first, err := fixture.Adapter.StartTurn(ctx, request)
	if err != nil || first == nil {
		t.Fatalf("start first session turn: %v", err)
	}
	firstEvents := eventReader{t: t, ctx: ctx, events: first.Events()}
	firstEvents.next("lifecycle.started")
	requireRejectedSessionStart(t, ctx, fixture.Adapter, request, dgruntime.ErrConcurrentTurn)
	fixture.FinishFirst()
	requireWait(t, ctx, first, nil)
	requireRejectedSessionStart(t, ctx, fixture.Adapter, request, dgruntime.ErrTurnEventsPending)
	requireSessionUsage(t, &firstEvents, 10)
	firstEvents.next("lifecycle.succeeded")

	changed := request
	changed.WorkingDir = "/another-workspace"
	requireRejectedSessionStart(t, ctx, fixture.Adapter, changed, dgruntime.ErrSessionConfiguration)
	request.Prompt = "Second session turn."
	second, err := fixture.Adapter.StartTurn(ctx, request)
	if err != nil || second == nil {
		t.Fatalf("start second session turn: %v", err)
	}
	secondEvents := eventReader{t: t, ctx: ctx, events: second.Events()}
	secondEvents.next("lifecycle.started")
	requireSessionUsage(t, &secondEvents, 30)

	if fixture.Steering {
		requireSteer(t, ctx, first, SteeringText, dgruntime.ErrClosed)
		for _, invalid := range []string{"", " \t", "\xff", strings.Repeat("x", dgruntime.MaximumSteeringBytes+1)} {
			requireSteer(t, ctx, second, invalid, dgruntime.ErrSteeringInput)
		}
		cancelled, stop := context.WithCancel(ctx)
		stop()
		requireSteer(t, cancelled, second, SteeringText, context.Canceled)
		requireSteer(t, ctx, second, SteeringText, nil)
	} else {
		requireSteer(t, ctx, second, SteeringText, dgruntime.ErrSteeringUnsupported)
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.Interrupt(ctx); !errors.Is(err, dgruntime.ErrClosed) {
		t.Fatal("retired turn retained interrupt authority", err)
	}
	if err := second.Interrupt(ctx); err != nil {
		t.Fatal(err)
	}
	secondEvents.next("lifecycle.cancelled")
	requireWait(t, ctx, first, nil)
	requireWait(t, ctx, second, dgruntime.ErrTurnInterrupted)
	if fixture.Steering {
		requireSteer(t, ctx, second, SteeringText, dgruntime.ErrClosed)
	}
	if err := fixture.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Adapter.Close(); err != nil {
		t.Fatal(err)
	}
	requireRejectedSessionStart(t, ctx, fixture.Adapter, request, dgruntime.ErrClosed)
}

func requireRejectedSessionStart(t *testing.T, ctx context.Context, adapter dgruntime.SessionAdapter, request dgruntime.StartRequest, want error) {
	t.Helper()
	turn, err := adapter.StartTurn(ctx, request)
	requireSafeError(t, err)
	if turn != nil || !errors.Is(err, want) {
		t.Fatalf("session start result = %v, want %v", err, want)
	}
}

func requireSessionUsage(t *testing.T, events *eventReader, total int) {
	t.Helper()
	payload := events.next("usage.session.recorded").Payload
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	usage, err := domain.ParseUsageSnapshot(encoded)
	if err != nil || usage != (domain.Usage{InputTokens: total, TotalTokens: total}) {
		t.Fatalf("session usage snapshot changed: %v, %v", usage, err)
	}
}

func requireSteer(t *testing.T, ctx context.Context, turn dgruntime.Turn, text string, want error) {
	t.Helper()
	err := dgruntime.Steer(ctx, turn, text)
	requireSafeError(t, err)
	if !errors.Is(err, want) {
		t.Fatalf("steering result = %v, want %v", err, want)
	}
}
