package publication_test

import (
	"testing"

	"github.com/asabla/dataground/internal/lifecycle/publication"
)

func TestPublicationTransitions(t *testing.T) {
	t.Parallel()

	valid := [][2]publication.State{
		{publication.StateQueued, publication.StateValidating},
		{publication.StateValidating, publication.StateApplying},
		{publication.StateApplying, publication.StateObserving},
		{publication.StateObserving, publication.StatePublished},
		{publication.StateObserving, publication.StateApplying},
		{publication.StateFailed, publication.StateQueued},
	}
	for _, transition := range valid {
		if err := publication.ValidateTransition(transition[0], transition[1]); err != nil {
			t.Errorf("expected transition %q -> %q: %v", transition[0], transition[1], err)
		}
	}

	invalid := [][2]publication.State{
		{publication.StateQueued, publication.StatePublished},
		{publication.StatePublished, publication.StateApplying},
		{publication.StateCancelled, publication.StateQueued},
	}
	for _, transition := range invalid {
		if err := publication.ValidateTransition(transition[0], transition[1]); err == nil {
			t.Errorf("expected transition %q -> %q to fail", transition[0], transition[1])
		}
	}
}

func TestCancellationPreventsPublicationEffects(t *testing.T) {
	t.Parallel()

	if publication.AllowsEffect(publication.CommandCancel, publication.StateApplying, "publish-revision") {
		t.Fatal("cancellation allowed a new publication effect")
	}
	if !publication.AllowsEffect(publication.CommandCancel, publication.StateApplying, "cancel-publication") {
		t.Fatal("cancellation did not allow its cleanup effect")
	}
	if publication.AllowsEffect(publication.CommandPublish, publication.StatePublished, "publish-revision") {
		t.Fatal("terminal publication allowed a new effect")
	}
}

func TestPublicationDuplicateObservationsAndTerminalRetry(t *testing.T) {
	t.Parallel()
	for _, state := range []publication.State{publication.StateQueued, publication.StateValidating, publication.StateApplying, publication.StateObserving} {
		if err := publication.ValidateTransition(state, state); err != nil {
			t.Errorf("repeated %q observation: %v", state, err)
		}
	}
	for _, terminal := range []publication.State{publication.StateFailed, publication.StateCancelled, publication.StatePublished} {
		if !publication.IsTerminal(terminal) {
			t.Errorf("%q is not terminal", terminal)
		}
		if publication.CanTransition(terminal, terminal) {
			t.Errorf("terminal observation %q attempted another transition", terminal)
		}
		if got, want := publication.CanTransition(terminal, publication.StateQueued), terminal == publication.StateFailed; got != want {
			t.Errorf("%q retry allowed=%t, want %t", terminal, got, want)
		}
	}
}
