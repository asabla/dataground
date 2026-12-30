package runtime

import (
	"context"
	"time"
)

// FollowupPermit belongs to one committed synthetic turn reservation.
// Recording a terminal observation grants no authority to run another turn.
type FollowupPermit struct {
	Deadline time.Time
	Record   func(context.Context, string) error
}
