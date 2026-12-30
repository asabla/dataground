package codex

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

type observationProbe struct {
	target authz.FollowupTarget
	route  authz.HostRoute
	got    dgruntime.FollowupObservation
}

func (p *observationProbe) RecordFollowupObservation(_ context.Context, t authz.FollowupTarget, r authz.HostRoute, o dgruntime.FollowupObservation) error {
	if t != p.target || r != p.route || !o.Valid() {
		return ErrCheckpoint
	}
	p.got = o
	return nil
}

func TestOfflineOwnerRequiresExactFollowupEvidence(t *testing.T) {
	checkpoint := authz.CheckpointTarget{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), CheckpointID: identity.New("cpt")}
	target, err := authz.NewFollowupTarget(checkpoint, identity.New("trn"), "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	route := authz.HostRoute{Source: identity.New("hst"), Destination: identity.New("hst"), WitnessKey: [32]byte{1}}
	ref := OfflineLaunch{Target: checkpoint, HostID: route.Destination, AttemptID: identity.New("cor"), Binding: [32]byte{1}}
	for _, scenario := range []string{"completed", "interrupted", "failed", "wrong host", "missing resume", "wrong prompt", "extra input", "steering", "duplicate start", "lost reply", "wrong reply", "retired turn", "wrong thread", "wrong turn", "no terminal", "duplicate status", "duplicate reply ID", "conflicting terminal", "unknown"} {
		t.Run(scenario, func(t *testing.T) {
			o := OfflineProcessOwner{scope: OfflineScope{WorkingDir: "/private/workspace"}, target: checkpoint, ref: ref, route: route, hostID: route.Destination, retained: &queueSession{}}
			probe := observationProbe{target: target, route: route}
			if !errors.Is(o.WatchFollowup(target, nil), ErrCheckpoint) {
				t.Fatal("missing writer")
			}
			if scenario == "wrong host" {
				o.hostID = route.Source
				if !errors.Is(o.WatchFollowup(target, &probe), ErrCheckpoint) {
					t.Fatal("watched on source")
				}
				return
			}
			if err := o.WatchFollowup(target, &probe); err != nil {
				t.Fatal(err)
			}
			if !errors.Is(o.WatchFollowup(target, &probe), ErrCheckpoint) {
				t.Fatal("replaced existing observation")
			}
			if scenario != "missing resume" {
				response, err := json.Marshal(map[string]any{"id": 1, "result": resumeFixture()})
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := o.confirmResume(response, 1); !ok {
					t.Fatal("resume")
				}
			}
			start := `{"id":2,"method":"turn/start","params":{"input":[{"text":"synthetic","type":"text"}],"threadId":"thread"}}`
			reply := `{"id":2,"result":{"turn":{"id":"two"}}}`
			terminal := `{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"two","status":"completed"}}}`
			w := o.observer
			switch scenario {
			case "duplicate status":
				terminal = strings.Replace(terminal, `"status":`, `"Status":"failed","status":`, 1)
			case "duplicate reply ID":
				reply = strings.Replace(reply, `"id":2`, `"id":3,"id":2`, 1)
			case "wrong prompt":
				start = strings.Replace(start, "synthetic", "changed", 1)
			case "extra input":
				start = strings.Replace(start, `"input":`, `"input":[],"input":`, 1)
			case "steering":
				w.sent([]byte(`{"id":3,"method":"turn/steer"}`))
			case "duplicate start":
				w.sent([]byte(start))
			case "wrong reply":
				reply = strings.Replace(reply, "2", "3", 1)
			case "retired turn":
				reply = strings.Replace(reply, "two", "one", 1)
				terminal = strings.Replace(terminal, "two", "one", 1)
			case "wrong thread":
				terminal = strings.Replace(terminal, `"thread"`, `"other"`, 1)
			case "wrong turn":
				terminal = strings.Replace(terminal, "two", "other", 1)
			case "failed", "interrupted", "unknown":
				terminal = strings.Replace(terminal, `"completed"`, `"`+scenario+`"`, 1)
			}
			w.sent([]byte(start))
			if scenario != "lost reply" {
				_ = o.captureResponse(t.Context(), []byte(reply))
			}
			if probe.got.Valid() {
				t.Fatal("published incomplete evidence")
			}
			var err error
			if scenario != "no terminal" {
				err = o.captureResponse(t.Context(), []byte(terminal))
			}
			if scenario == "conflicting terminal" {
				first := probe.got
				err = o.captureResponse(t.Context(), []byte(strings.Replace(terminal, `"completed"`, `"failed"`, 1)))
				if !errors.Is(err, ErrCheckpoint) || first.Status != "completed" || probe.got != first {
					t.Fatal("overwrote the first terminal frame")
				}
				return
			}
			w.finish()
			if w.thread != "" || w.turn != "" || len(w.retired) != 0 || w.writer != nil {
				t.Fatal("retained native identity or writer")
			}
			switch scenario {
			case "no terminal":
				if probe.got.Valid() {
					t.Fatal("published absent completion")
				}
			case "completed", "failed", "interrupted":
				if err != nil || probe.got.Status != scenario || probe.got.LaunchID != ref.AttemptID || probe.got.Binding != ref.Binding {
					t.Fatal("lost observation", err)
				}
			default:
				if !errors.Is(err, ErrCheckpoint) || probe.got.Valid() {
					t.Fatal("accepted ambiguous evidence", err)
				}
			}
		})
	}
}
