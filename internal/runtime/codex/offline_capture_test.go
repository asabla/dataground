package codex

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/asabla/dataground/internal/authz"
	"github.com/asabla/dataground/internal/identity"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

type observationCommit func(context.Context, dgruntime.FollowupObservation) error

func (c observationCommit) RecordFollowupObservation(ctx context.Context, _ authz.FollowupTarget, _ authz.HostRoute, evidence dgruntime.FollowupObservation) error {
	return c(ctx, evidence)
}

func TestOfflineOwnerCommitsBeforeTerminalDelivery(t *testing.T) {
	for _, scenario := range []string{"commit", "lost reply", "unavailable", "timeout", "cancelled", "worker gone"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkpoint := authz.CheckpointTarget{IsolationDomainID: identity.New("iso"), SessionID: identity.New("ses"), CheckpointID: identity.New("cpt")}
				target, err := authz.NewFollowupTarget(checkpoint, identity.New("trn"), "synthetic")
				if err != nil {
					t.Fatal(err)
				}
				launch := OfflineLaunch{Target: checkpoint, AttemptID: identity.New("cor"), Binding: [32]byte{1}}
				var attempts []dgruntime.FollowupObservation
				var delivered bytes.Buffer
				commit := observationCommit(func(ctx context.Context, evidence dgruntime.FollowupObservation) error {
					if delivered.Len() != 0 {
						t.Fatal("terminal delivered before commit")
					}
					attempts = append(attempts, evidence)
					switch scenario {
					case "timeout":
						<-ctx.Done()
						return ctx.Err()
					case "unavailable":
						return errors.New("private database error")
					case "lost reply":
						if len(attempts) == 1 {
							return errors.New("reply lost")
						}
					}
					return nil
				})
				w := &followupObserver{target: target, writer: commit, thread: "thread", turn: "two", request: 2, resume: resumeProof{1}}
				owner := OfflineProcessOwner{ref: launch, observer: w}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if scenario == "cancelled" {
					cancel()
				}
				var out io.Writer = &delivered
				if scenario == "worker gone" {
					reader, writer := io.Pipe()
					reader.Close()
					defer writer.Close()
					out = writer
				}
				const frame = `{"method":"turn/completed","params":{"threadId":"thread","turn":{"id":"two","status":"completed"}}}` + "\n"
				start := time.Now()
				err = owner.forwardResponses(ctx, strings.NewReader(frame), out, io.Discard, &atomic.Uint64{})
				count := 1
				switch scenario {
				case "cancelled":
					count = 0
				case "lost reply", "unavailable":
					count = 2
				case "timeout":
					if time.Since(start) != 5*time.Second {
						t.Fatal("unbounded commit wait")
					}
				}
				if len(attempts) != count {
					t.Fatal("unexpected attempts", len(attempts))
				}
				for _, attempt := range attempts {
					if !attempt.Valid() || attempt != attempts[0] || attempt.Status != "completed" {
						t.Fatal("changed terminal evidence")
					}
				}
				switch scenario {
				case "commit", "lost reply":
					if err != nil || delivered.String() != frame {
						t.Fatal("missing terminal after commit", err)
					}
				case "worker gone":
					if delivered.Len() != 0 {
						t.Fatal("delivered to closed worker")
					}
				default:
					if err != ErrCheckpoint || delivered.Len() != 0 {
						t.Fatal("unconfirmed write released result", err)
					}
				}
			})
		})
	}
}
