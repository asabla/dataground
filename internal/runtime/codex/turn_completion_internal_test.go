package codex

import (
	"errors"
	"testing"

	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func TestNativeTurnCompletionNormalizesKnownTerminalOutcomes(t *testing.T) {
	for _, test := range []struct {
		status, event string
		err           error
	}{
		{status: "completed", event: "lifecycle.succeeded"},
		{status: "interrupted", event: "lifecycle.cancelled", err: dgruntime.ErrTurnInterrupted},
		{status: "failed", event: "lifecycle.failed", err: dgruntime.ErrTurnFailed},
		{status: "inProgress"},
	} {
		t.Run(test.status, func(t *testing.T) {
			outcome, known := nativeTurnCompletion(test.status)
			if known != (test.event != "") || outcome.event != test.event || !errors.Is(outcome.err, test.err) {
				t.Fatalf("terminal mapping = (%+v, %t), want %q/%v", outcome, known, test.event, test.err)
			}
		})
	}
}
