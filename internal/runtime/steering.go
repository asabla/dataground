package runtime

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

const MaximumSteeringBytes = 64 << 10

var (
	ErrSteeringUnsupported = errors.New("runtime turn does not support steering")
	ErrSteeringInput       = errors.New("runtime steering text is invalid")
	ErrSteeringPending     = errors.New("a steering command is awaiting acknowledgement")
)

// SteeringTurn is an optional capability on one active turn. Success means
// the runtime acknowledged input for this turn. It says nothing about output.
// The caller owns authorization, command ordering and durable receipts.
type SteeringTurn interface {
	Turn
	Steer(context.Context, string) error
}

// BoundSteeringTurn identifies one adapter handle across worker changes.
// The random binding must never be derived from native routing identifiers.
type BoundSteeringTurn interface {
	SteeringTurn
	SteeringBinding() [32]byte
}

// SteeringSuccessor lets an owner verify the immediate successor on the
// same runtime session without exporting native routing identifiers.
type SteeringSuccessor interface {
	BoundSteeringTurn
	Follows(previous SteeringTurn) bool
}

// Steer never substitutes a prompt, interruption or retry for unsupported input.
func Steer(ctx context.Context, turn Turn, text string) error {
	steering, ok := turn.(SteeringTurn)
	if !ok {
		return ErrSteeringUnsupported
	}
	return steering.Steer(ctx, text)
}

// ValidateSteeringText bounds one text input without rewriting its contents.
func ValidateSteeringText(text string) error {
	if len(text) > MaximumSteeringBytes || !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return ErrSteeringInput
	}
	return nil
}
