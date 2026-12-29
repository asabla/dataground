package interaction

import (
	"context"
	"sync/atomic"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/persistence"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

// ReclaimedTurn exposes only the authority the original turn retained.
type ReclaimedTurn struct {
	Active  *Session
	Retired *RetiredTurn
}

// Reclaim requires the same adapter handle, supplied by a trusted supervisor.
// Never start a new turn to recover a missing one. Retry a lost reply with
// the same owner ID and recovery observation.
func (g *Gateway) Reclaim(ctx context.Context, recovery persistence.SteeringRecovery, turn dgruntime.Turn, owner persistence.SteeringOwner) (ReclaimedTurn, error) {
	if ctx == nil || g == nil || g.repository == nil || g.policy == nil {
		return ReclaimedTurn{}, authz.ErrInvalid
	}
	handle, ok := turn.(dgruntime.BoundSteeringTurn)
	if !ok {
		return ReclaimedTurn{}, dgruntime.ErrSteeringUnsupported
	}
	retirement, err := g.repository.ReclaimSteeringTurn(ctx, recovery, owner, handle.SteeringBinding())
	if err != nil {
		return ReclaimedTurn{}, err
	}
	session := &Session{target: recovery.Target, turn: handle, owner: owner, gateway: g, retired: new(atomic.Bool)}
	if retirement != nil {
		session.retired.Store(true)
		return ReclaimedTurn{Retired: &RetiredTurn{previous: session, retirement: retirement}}, nil
	}
	return ReclaimedTurn{Active: session}, nil
}
