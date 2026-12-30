package runtime

import (
	"context"
	"time"
)

// FollowupPermit belongs to one committed synthetic turn reservation.
// Recording a terminal observation grants no authority to run another turn.
type FollowupPermit struct {
	Deadline time.Time
	// Renew rechecks the reserved input and extends only the attaching lease.
	// Check applies the same checks without prolonging a completed turn.
	Renew  func(context.Context) (time.Time, error)
	Check  func(context.Context) error
	Record func(context.Context, string) error
}

// FollowupObservation is private process-owner evidence. The owner pins the
// platform turn independently and never exports raw native IDs or messages.
type FollowupObservation struct {
	LaunchID       string
	Binding        [32]byte
	EvidenceDigest [32]byte
	Status         string
}

func (o FollowupObservation) Valid() bool {
	return o.LaunchID != "" && o.Binding != ([32]byte{}) && o.EvidenceDigest != ([32]byte{}) &&
		(o.Status == "completed" || o.Status == "failed" || o.Status == "interrupted")
}
