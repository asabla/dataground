package interaction

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/persistence"
)

const (
	heartbeatPeriod  = persistence.SteeringLeaseDuration / 3
	heartbeatTimeout = heartbeatPeriod / 2
)

var ErrAlreadySupervised = errors.New("steering turn already supervised")

// Copies of a session must share the same local stop signal. The database
// remains authoritative across processes and across separate claims.
type leaseState struct {
	transition chan struct{}
	started    atomic.Bool
	stopped    atomic.Bool
	retired    chan struct{}
}

func newLeaseState() *leaseState {
	return &leaseState{transition: make(chan struct{}, 1), retired: make(chan struct{})}
}

// Keep renewal and retirement ordered without extending a heartbeat
// deadline while another transition holds the local gate.
func (l *leaseState) enter(ctx context.Context) error {
	select {
	case l.transition <- struct{}{}:
		if l.stopped.Load() {
			l.leave()
			return ErrDisconnected
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *leaseState) leave() { <-l.transition }

func (l *leaseState) retire() {
	l.stopped.Store(true)
	close(l.retired)
}

// Supervise renews before returning and then independently of commands.
// The caller owns ctx and must join the result before releasing the worker.
// Retirement reports nil. Cancellation or failed renewal fences local use
// without interrupting the runtime or discarding a late acknowledgement.
func (s *Session) Supervise(ctx context.Context) (<-chan error, error) {
	if ctx == nil || s == nil || s.turn == nil {
		return nil, authz.ErrInvalid
	}
	return s.lease.supervise(ctx, s.Heartbeat)
}

func (l *leaseState) supervise(ctx context.Context, renew func(context.Context) (time.Time, error)) (<-chan error, error) {
	if !l.started.CompareAndSwap(false, true) {
		return nil, ErrAlreadySupervised
	}
	beat := func() error {
		bounded, cancel := context.WithTimeout(ctx, heartbeatTimeout)
		defer cancel()
		_, err := renew(bounded)
		if bounded.Err() != nil {
			return bounded.Err()
		}
		return err
	}
	if err := beat(); err != nil {
		l.stopped.Store(true)
		return nil, err
	}
	done := make(chan error, 1)
	go func() {
		err := l.watch(ctx, beat)
		l.stopped.Store(true)
		done <- err
		close(done)
	}()
	return done, nil
}

func (l *leaseState) watch(ctx context.Context, beat func() error) error {
	ticker := time.NewTicker(heartbeatPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-l.retired:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := beat(); err != nil {
				// A retirement can commit while a heartbeat waits for the gate.
				select {
				case <-l.retired:
					return nil
				default:
					return err
				}
			}
		}
	}
}

// WatchExpired reconciles one bounded page per tick, including on startup.
// Observations repeat until a worker reclaims a surviving handle. Callbacks
// must honor cancellation and tolerate repeated observations of a generation.
func (g *Gateway) WatchExpired(ctx context.Context, domain string, observe func(context.Context, persistence.SteeringRecovery) error) error {
	if ctx == nil || g == nil || g.repository == nil || domain == "" || observe == nil {
		return authz.ErrInvalid
	}
	const pageSize = 100
	ticker := time.NewTicker(heartbeatPeriod)
	defer ticker.Stop()
	cursor := ""
	for {
		pageCtx, cancel := context.WithTimeout(ctx, heartbeatTimeout)
		targets, err := g.repository.ExpiredSteeringTurns(pageCtx, domain, cursor, pageSize)
		cancel()
		if err != nil {
			return err
		}
		for _, target := range targets {
			if err := ctx.Err(); err != nil {
				return err
			}
			checkCtx, cancel := context.WithTimeout(ctx, heartbeatTimeout)
			result, err := g.repository.ReconcileSteeringOwner(checkCtx, target)
			cancel()
			// A competing sweep can replace or advance this turn after discovery.
			if errors.Is(err, persistence.ErrSteeringConflict) || errors.Is(err, persistence.ErrSteeringLeaseLost) {
				continue
			}
			if err != nil {
				return err
			}
			if err := observe(ctx, result); err != nil {
				return err
			}
		}
		cursor = ""
		if len(targets) == pageSize {
			cursor = targets[len(targets)-1].SessionID
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
