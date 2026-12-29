package codex

import (
	"bytes"
	"context"
	"encoding/json"

	dgruntime "github.com/asabla/dataground/internal/runtime"
)

// Only sequential sessions expose steering. Ordinary invocation turns have
// no command authority beyond the worker's existing interaction contract.
type sessionTurn struct {
	*Client
	binding  [32]byte
	steering bool // protected by stateMu
}

var _ dgruntime.SteeringSuccessor = (*sessionTurn)(nil)

func (turn *sessionTurn) SteeringBinding() [32]byte { return turn.binding }

func (turn *sessionTurn) Follows(previous dgruntime.SteeringTurn) bool {
	prior, ok := previous.(*sessionTurn)
	if !ok || prior == nil || turn == nil || prior.connection != turn.connection || turn.sessionIndex != prior.sessionIndex+1 {
		return false
	}
	turn.connectionMu.Lock()
	defer turn.connectionMu.Unlock()
	return turn.active == turn.Client
}

func (turn *sessionTurn) Steer(ctx context.Context, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := dgruntime.ValidateSteeringText(text); err != nil {
		return err
	}
	turn.stateMu.Lock()
	if turn.interactionsClosed {
		turn.stateMu.Unlock()
		return dgruntime.ErrClosed
	}
	if turn.steering {
		turn.stateMu.Unlock()
		return dgruntime.ErrSteeringPending
	}
	threadID, turnID := turn.threadID, turn.turnID
	turn.steering = true
	turn.inFlightCommands++
	turn.stateMu.Unlock()
	defer func() {
		turn.stateMu.Lock()
		turn.steering = false
		turn.inFlightCommands--
		turn.stateMu.Unlock()
	}()

	// An interrupt or completion can retire the turn while another command
	// owns the writer. expectedTurnId also guards the native side of that race.
	active := func() error {
		turn.stateMu.Lock()
		defer turn.stateMu.Unlock()
		if turn.interactionsClosed {
			return dgruntime.ErrClosed
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, protocolWriteTimeout)
	defer cancel()
	var result json.RawMessage
	err := turn.requestGuarded(ctx, "turn/steer", map[string]any{
		"threadId": threadID, "expectedTurnId": turnID,
		"input": []map[string]string{{"type": "text", "text": text}},
	}, &result, active)
	if err != nil {
		return err
	}
	if !acknowledgesSteering(result, turnID) {
		return turn.protocolFailure("steering acknowledgement does not match the active turn")
	}
	return nil
}

// The pinned response has exactly one field. A duplicate target must never
// overwrite a conflicting one. The transport already decoded one JSON value.
func acknowledgesSteering(result json.RawMessage, turnID string) bool {
	decoder := json.NewDecoder(bytes.NewReader(result))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	if key, err := decoder.Token(); err != nil || key != "turnId" {
		return false
	}
	var id string
	return decoder.Decode(&id) == nil && id == turnID && !decoder.More()
}
