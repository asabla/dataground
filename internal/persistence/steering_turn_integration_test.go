package persistence_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	"github.com/asabla/dataground/internal/interaction"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func (turn *syntheticSteeringTurn) Wait(context.Context) error     { return turn.terminal }
func (turn *syntheticSteeringTurn) Events() <-chan dgruntime.Event { return turn.events }
func (turn *syntheticSteeringTurn) Follows(previous dgruntime.SteeringTurn) bool {
	return previous == turn.previous
}

func TestSteeringHandoffPreservesVersionAndReceiptScope(t *testing.T) {
	f := newSteeringFixture(t)
	const allow = "permit(principal,action,resource);"
	first := f.bind(t, allow)
	credential := []byte("first")
	cmd := steeringCommand(1, 0)
	original, err := first.Steer(f.ctx, credential, cmd)
	if err != nil {
		t.Fatal(err)
	}
	database, err := persistence.OpenSQL(f.ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := persistence.MigrateDownTo(f.ctx, database, 89); err != nil {
		t.Fatal(err)
	}
	if err := persistence.MigrateUp(f.ctx, database); err != nil {
		t.Fatal(err)
	}
	if _, err := f.session.Retire(f.ctx, 0); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("stale version retired turn", err)
	}
	retired, err := f.session.Retire(f.ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Steer(f.ctx, credential, steeringCommand(2, 1)); !errors.Is(err, interaction.ErrDisconnected) {
		t.Fatal("stale controller survived", err)
	}
	if _, err := f.session.Connect(f.ctx, credential); !errors.Is(err, interaction.ErrDisconnected) {
		t.Fatal("retired turn accepted connection", err)
	}
	target := f.target
	target.TurnID = identity.New("trn")
	next := &syntheticSteeringTurn{previous: f.turn, terminal: dgruntime.ErrTurnInterrupted}
	if _, err := retired.AttachNext(f.ctx, target.TurnID, &syntheticSteeringTurn{}); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("unrelated native turn accepted", err)
	}
	if _, err := retired.AttachNext(f.ctx, f.target.TurnID, next); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("reused platform turn", err)
	}
	session, err := retired.AttachNext(f.ctx, target.TurnID, next)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := retired.AttachNext(f.ctx, identity.New("trn"), next); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("created a sibling turn", err)
	}
	prior := f.policy
	policy, err := authz.NewSteeringPolicy(target, "controllers", []byte(allow))
	if err != nil {
		t.Fatal(err)
	}
	f.policy = func(ctx context.Context, scope authz.SteeringTarget) *authz.SteeringPolicy {
		if scope == target {
			return policy
		}
		return prior(ctx, scope)
	}
	second, err := session.Connect(f.ctx, credential)
	if err != nil {
		t.Fatal(err)
	}
	for _, conflict := range []interaction.Command{cmd, steeringCommand(1, 0)} {
		if _, err := second.Steer(f.ctx, credential, conflict); !errors.Is(err, persistence.ErrSteeringConflict) {
			t.Fatal("reused old receipt or reset session version", err)
		}
	}
	receipt, err := second.Steer(f.ctx, credential, steeringCommand(1, 1))
	if err != nil || receipt.Request.Target != target || receipt.ServerSequence != 2 || receipt.Status != persistence.SteeringAcknowledged {
		t.Fatal("lost successor attribution", err)
	}
	if _, err := session.Retire(f.ctx, 2); err != nil {
		t.Fatal(err)
	}
	if got, err := f.gateway(t, f.repo).Recover(f.ctx, f.target, credential, cmd); err != nil || got != original || f.turn.calls.Load() != 1 || next.calls.Load() != 1 {
		t.Fatal("history crossed turns or repeated input", err)
	}
	if err := persistence.MigrateDownTo(f.ctx, database, 89); err == nil || !strings.Contains(err.Error(), "cannot discard steering handoff history") {
		t.Fatal("downgrade lost history", err)
	}
}

func TestSteeringRetirementRequiresKnownTerminalAndDrainedEvents(t *testing.T) {
	f := newSteeringFixture(t)
	f.bind(t, "permit(principal,action,resource);")
	ctx, cancel := context.WithCancel(f.ctx)
	cancel()
	if _, err := f.session.Retire(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.turn.terminal = dgruntime.ErrClosed
	if _, err := f.session.Retire(f.ctx, 0); !errors.Is(err, dgruntime.ErrClosed) {
		t.Fatal("transport closure retired turn", err)
	}
	f.turn.terminal = dgruntime.ErrTurnFailed
	f.turn.events = make(chan dgruntime.Event, 1)
	f.turn.events <- dgruntime.Event{}
	if _, err := f.session.Retire(f.ctx, 0); !errors.Is(err, dgruntime.ErrTurnEventsPending) {
		t.Fatal("pending events retired", err)
	}
	<-f.turn.events
	if _, err := f.session.Retire(f.ctx, 0); err != nil {
		t.Fatal(err)
	}
	var outcome string
	if err := f.pool.QueryRow(f.ctx, "SELECT terminal_outcome FROM session_steering_retirements WHERE session_id=$1", f.target.SessionID).Scan(&outcome); err != nil || outcome != "failed" {
		t.Fatal("lost actual terminal outcome", err)
	}
}

func TestSteeringRetirementWithholdsOnlyUnclaimedReservation(t *testing.T) {
	f := newSteeringFixture(t)
	f.bind(t, "permit(principal,action,resource);")
	cmd := steeringCommand(1, 0)
	request := authz.SteeringRequest{Target: f.target, ConnectionID: identity.New("con"), CommandID: cmd.ID, CorrelationID: identity.New("cor"), ClientSequence: 1}
	entry, err := f.policy(f.ctx, f.target).Decide(f.ctx, f.actor, request, authz.SteeringEntry)
	if err != nil {
		t.Fatal(err)
	}
	_, reserved, err := f.repo.AdmitSteering(f.ctx, entry, sha256.Sum256([]byte(cmd.Text)), false)
	if err != nil || reserved == nil {
		t.Fatal(err)
	}
	if _, err := f.session.Retire(f.ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.AuthorizeSteeringEffect(f.ctx, reserved, func(context.Context) (authz.SteeringDecision, error) {
		t.Fatal("late claim reached policy")
		return authz.SteeringDecision{}, nil
	}); !errors.Is(err, persistence.ErrSteeringConflict) {
		t.Fatal("late effect acquired permission", err)
	}
	if result, err := f.gateway(t, f.repo).Recover(f.ctx, f.target, []byte("first"), cmd); err != nil || result.Status != persistence.SteeringWithheld || f.turn.calls.Load() != 0 {
		t.Fatal("unclaimed command stayed ambiguous", err)
	}
}

func TestSteeringRetirementWaitsForAcknowledgement(t *testing.T) {
	f := newSteeringFixture(t)
	controller := f.bind(t, "permit(principal,action,resource);")
	f.turn.send = func(context.Context, string) error {
		if _, err := f.session.Retire(f.ctx, 1); !errors.Is(err, persistence.ErrSteeringUnknown) {
			t.Fatal("retired during delivery", err)
		}
		return errors.New("lost acknowledgement")
	}
	if _, err := controller.Steer(f.ctx, []byte("first"), steeringCommand(1, 0)); !errors.Is(err, persistence.ErrSteeringUnknown) {
		t.Fatal(err)
	}
	if _, err := f.session.Retire(f.ctx, 1); !errors.Is(err, persistence.ErrSteeringUnknown) || f.turn.calls.Load() != 1 {
		t.Fatal("retired an ambiguous command", err)
	}
}
