package persistence_test

import (
	"context"
	"errors"
	"testing"

	"github.com/asabla/dataground/internal/interaction"
	"github.com/asabla/dataground/internal/persistence"
)

func TestSteeringSupervisionFencesCancelledWorkerAndReclaimsSurvivor(t *testing.T) {
	f := newSteeringFixture(t)
	conn := f.bind(t, "permit(principal,action,resource);")
	ctx, stop := context.WithCancel(f.ctx)
	defer stop()
	done, err := f.session.Supervise(ctx)
	if err != nil {
		t.Fatal(err)
	}
	copySession := *f.session
	if _, err := copySession.Supervise(ctx); !errors.Is(err, interaction.ErrAlreadySupervised) {
		t.Fatal("started duplicate supervisor", err)
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("missing cancellation", err)
	}
	if _, err := conn.Steer(f.ctx, []byte("first"), steeringCommand(1, 0)); !errors.Is(err, interaction.ErrDisconnected) {
		t.Fatal("cancelled worker steered", err)
	}
	if _, err := copySession.Heartbeat(f.ctx); !errors.Is(err, interaction.ErrDisconnected) {
		t.Fatal("cancelled worker renewed", err)
	}
	if _, err := copySession.Retire(f.ctx, 0); !errors.Is(err, interaction.ErrDisconnected) {
		t.Fatal("cancelled worker retired", err)
	}
	f.expireOwner(t)
	replacement := f.gateway(t, persistence.NewRepository(f.pool))
	sweep, cancel := context.WithCancel(f.ctx)
	defer cancel()
	var active *interaction.Session
	err = replacement.WatchExpired(sweep, f.target.IsolationDomainID, func(ctx context.Context, observation persistence.SteeringRecovery) error {
		if observation.Target != f.target || observation.Generation != 1 {
			return errors.New("wrong recovery scope")
		}
		granted, err := replacement.Reclaim(ctx, observation, f.turn, persistence.NewSteeringOwner())
		if err != nil {
			return err
		}
		active = granted.Active
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || active == nil {
		t.Fatal("failed to reclaim surviving handle", err)
	}
	finished, err := active.Supervise(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := active.Retire(f.ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil || f.turn.calls.Load() != 0 {
		t.Fatal("retirement did not stop renewal cleanly", err)
	}
}

func TestSteeringSupervisionPreservesInflightAcknowledgement(t *testing.T) {
	f := newSteeringFixture(t)
	conn := f.bind(t, "permit(principal,action,resource);")
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	done, err := f.session.Supervise(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.turn.send = func(context.Context, string) error {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		return nil
	}
	cmd := steeringCommand(1, 0)
	ack, err := conn.Steer(f.ctx, []byte("first"), cmd)
	if err != nil || ack.Status != persistence.SteeringAcknowledged {
		t.Fatal("lost acknowledgement", err)
	}
	if receipt, err := f.gateway(t, f.repo).Recover(f.ctx, f.target, []byte("first"), cmd); err != nil || receipt != ack || f.turn.calls.Load() != 1 {
		t.Fatal("receipt changed", err)
	}
}
