package runtimetest

import (
	"context"
	"errors"
	"testing"

	dgruntime "github.com/asabla/dataground/internal/runtime"
)

func TestDeterministicSequentialSession(t *testing.T) {
	for name, enabled := range map[string]bool{"unsupported": false, "steering": true} {
		t.Run(name, func(t *testing.T) {
			session := &modelSession{steering: enabled}
			RunSequentialSession(t, SequentialSessionFixture{
				Adapter: session, Steering: enabled, FinishFirst: session.finishFirst,
				Verify: func(context.Context) error {
					if session.starts != 2 || session.current.interrupts != 1 {
						return errors.New("wrong number of turns or interrupts")
					}
					if enabled && (len(session.inputs) != 1 || session.inputs[0] != SteeringText) {
						return errors.New("steering input changed or repeated")
					}
					return nil
				},
			})
		})
	}
}

type modelSession struct {
	current          *modelAdapter
	starts           int
	closed, steering bool
	inputs           []string
}

func (s *modelSession) StartTurn(ctx context.Context, request dgruntime.StartRequest) (dgruntime.Turn, error) {
	switch {
	case s.closed:
		return nil, dgruntime.ErrClosed
	case s.current != nil && !s.current.finished:
		return nil, dgruntime.ErrConcurrentTurn
	case s.current != nil && len(s.current.events) > 0:
		return nil, dgruntime.ErrTurnEventsPending
	case request.WorkingDir != "/workspace":
		return nil, dgruntime.ErrSessionConfiguration
	}
	m := &modelAdapter{events: make(chan dgruntime.Event, 4), done: make(chan struct{})}
	if _, err := m.Start(ctx, request); err != nil {
		return nil, err
	}
	s.current = m
	s.starts++
	if s.starts == 2 {
		m.emit("usage.session.recorded", map[string]any{"inputTokens": 30, "outputTokens": 0, "totalTokens": 30})
	}
	if s.steering {
		return modelSteeringTurn{m, s}, nil
	}
	return m, nil
}

func (s *modelSession) finishFirst() {
	if s.starts == 1 && !s.current.finished {
		s.current.emit("usage.session.recorded", map[string]any{"inputTokens": 10, "outputTokens": 0, "totalTokens": 10})
		s.current.emit("lifecycle.succeeded", map[string]any{"message": "Runtime turn completed."})
		s.current.finish(nil)
	}
}

func (s *modelSession) Close() error {
	s.closed = true
	if s.current != nil {
		return s.current.Close()
	}
	return nil
}

type modelSteeringTurn struct {
	*modelAdapter
	session *modelSession
}

func (turn modelSteeringTurn) Steer(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := dgruntime.ValidateSteeringText(text); err != nil {
		return err
	}
	if turn.finished {
		return dgruntime.ErrClosed
	}
	turn.session.inputs = append(turn.session.inputs, text)
	return nil
}
