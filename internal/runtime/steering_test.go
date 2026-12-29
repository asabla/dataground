package runtime

import (
	"context"
	"strings"
	"testing"
)

func TestSteeringTextByteLimit(t *testing.T) {
	exact := strings.Repeat("é", MaximumSteeringBytes/2)
	if err := ValidateSteeringText(exact); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"", " \t\n", "\xff", exact + "x"} {
		if ValidateSteeringText(text) != ErrSteeringInput {
			t.Fatal("invalid steering input accepted")
		}
	}
}

type steeringRecorder struct {
	Turn
	calls int
	text  string
}

func (recorder *steeringRecorder) Steer(_ context.Context, text string) error {
	recorder.calls++
	recorder.text = text
	return ErrSteeringPending
}

func TestSteeringPreservesAdapterDecisionWithoutFallback(t *testing.T) {
	recorder := &steeringRecorder{}
	const text = "  leave formatting unchanged\n"
	if err := Steer(t.Context(), recorder, text); err != ErrSteeringPending || recorder.calls != 1 || recorder.text != text {
		t.Fatal("adapter decision or steering input was changed")
	}
	// Hiding the optional capability must not trigger an interrupt.
	ordinary := struct{ Turn }{recorder}
	if err := Steer(t.Context(), ordinary, text); err != ErrSteeringUnsupported || recorder.calls != 1 {
		t.Fatal("unsupported turn accepted input")
	}
}
