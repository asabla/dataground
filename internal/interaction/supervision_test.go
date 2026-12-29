package interaction

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/asabla/dataground/internal/persistence"
)

func TestLeaseSupervisionSchedulesAndStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := newLeaseState()
		var calls atomic.Int32
		renew := func(ctx context.Context) (time.Time, error) {
			if calls.Add(1) == 3 {
				return time.Time{}, persistence.ErrSteeringLeaseLost
			}
			return time.Now().Add(persistence.SteeringLeaseDuration), ctx.Err()
		}
		done, err := lease.supervise(t.Context(), renew)
		if err != nil || calls.Load() != 1 {
			t.Fatal("missing initial renewal", err)
		}
		if _, err := lease.supervise(t.Context(), renew); !errors.Is(err, ErrAlreadySupervised) {
			t.Fatal("duplicate loop", err)
		}
		synctest.Wait()
		time.Sleep(heartbeatPeriod)
		synctest.Wait()
		if calls.Load() != 2 {
			t.Fatal("unexpected renewal count", calls.Load())
		}
		if err := <-done; !errors.Is(err, persistence.ErrSteeringLeaseLost) || !lease.stopped.Load() {
			t.Fatal("lost worker continued", err)
		}
		time.Sleep(persistence.SteeringLeaseDuration)
		if calls.Load() != 3 {
			t.Fatal("renewal after lease loss")
		}
	})
}

func TestLeaseSupervisionBoundsWaitAndFencesFailedStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := newLeaseState()
		if err := lease.enter(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer lease.leave()
		start := time.Now()
		done, err := lease.supervise(t.Context(), func(ctx context.Context) (time.Time, error) { return time.Time{}, lease.enter(ctx) })
		if done != nil || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != heartbeatTimeout || !lease.stopped.Load() {
			t.Fatal("initial renewal was not bounded", err)
		}
	})
}
