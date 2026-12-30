package codex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"sync/atomic"
	"time"
)

// A successful read alone says nothing about the effective approval and
// sandbox policy. Only the trusted owner that received and checked the full
// native reply may emit this evidence on its separate confirmation pipe.
type resumeProof [sha256.Size]byte

const (
	exitConfirmed   byte = 1
	resumeConfirmed byte = 2
)

var ErrResumeUnconfirmed = errors.New("offline native resume unconfirmed")

func resumeDigest(ref OfflineLaunch, requestID uint64, thread offlineThread) resumeProof {
	data, _ := json.Marshal(struct {
		Launch  OfflineLaunch
		Request uint64
		Thread  string
		History [32]byte
	}{ref, requestID, thread.ID, historyDigest(thread.Turns)})
	return sha256.Sum256(data)
}

func (o *OfflineProcessOwner) confirmResume(frame []byte, id uint64) (resumeProof, bool) {
	var msg wireMessage
	if json.Unmarshal(frame, &msg) != nil || msg.Method != "" || len(msg.JSONRPC) != 0 || msg.Error != nil {
		return resumeProof{}, false
	}
	got, ok := numericID(msg.ID)
	if !ok || got != id {
		return resumeProof{}, false
	}
	var response offlineThreadResponse
	if json.Unmarshal(msg.Result, &response) != nil || !response.valid(o.scope) {
		return resumeProof{}, false
	}
	proof := resumeDigest(o.ref, id, response.Thread)
	if o.observer != nil {
		o.observer.resumed(response.Thread, proof)
	}
	return proof, true
}

func (o *OfflineProcessOwner) forwardResponses(ctx context.Context, source io.Reader, out, control io.Writer, resumeID *atomic.Uint64) error {
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 64<<10), maxFrameBytes)
	confirmed := false
	for scanner.Scan() {
		if id := resumeID.Load(); id != 0 && !confirmed {
			if proof, ok := o.confirmResume(scanner.Bytes(), id); ok {
				if _, err := control.Write(append([]byte{resumeConfirmed}, proof[:]...)); err != nil {
					return nil
				}
				confirmed = true
			}
		}
		if o.observer != nil {
			if err := o.captureResponse(ctx, scanner.Bytes()); err != nil {
				return err
			}
		}
		frame := append(scanner.Bytes(), '\n')
		if n, err := out.Write(frame); err != nil || n != len(frame) {
			return nil
		}
	}
	return nil
}

func (s *OfflineSession) requestThread(ctx context.Context, method string, params map[string]any, prior *offlineContinuation) (offlineThread, error) {
	client := s.session.transport
	var response offlineThreadResponse
	pipe, ok := s.process.RuntimeSession.(*pipeSession)
	if prior != nil && ok {
		return s.resumeOnPipe(ctx, pipe, params, prior)
	}
	if err := client.request(ctx, method, params, &response); err != nil {
		return offlineThread{}, err
	}
	if !response.valid(s.scope) {
		return offlineThread{}, ErrCheckpoint
	}
	return response.Thread, nil
}

// Preserve the pending ID during read-back. A late reply can only complete
// this same request. Never send thread/resume a second time.
func (s *OfflineSession) resumeOnPipe(ctx context.Context, pipe *pipeSession, params map[string]any, prior *offlineContinuation) (offlineThread, error) {
	client := s.session.transport
	id, replies := client.reserveResponse()
	defer client.forgetResponse(id)
	if err := client.write(ctx, map[string]any{"id": id, "method": "thread/resume", "params": params}); err != nil {
		return offlineThread{}, err
	}
	var proof resumeProof
	// Allow ordinary delivery to win. A separate bounded wait covers a
	// live transport whose upstream never returned a native decision.
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case message := <-replies:
			var response offlineThreadResponse
			if err := client.decodeResponse(message, "thread/resume", &response); err != nil {
				return offlineThread{}, err
			}
			if !response.valid(s.scope) {
				return offlineThread{}, ErrCheckpoint
			}
			return response.Thread, nil
		case proof = <-pipe.proof:
			timer.Reset(250 * time.Millisecond)
		case <-timer.C:
			if proof == (resumeProof{}) {
				return offlineThread{}, ErrResumeUnconfirmed
			}
			observed, err := s.observeResume(ctx, pipe.ref, id, proof, prior)
			if err != nil {
				return offlineThread{}, err
			}
			// Never ignore a contradictory reply that arrived during the two
			// observations. The ordered pipe has now delivered both replies.
			select {
			case message := <-replies:
				var late offlineThreadResponse
				if client.decodeResponse(message, "thread/resume", &late) != nil || !late.valid(s.scope) || resumeDigest(pipe.ref, id, late.Thread) != proof {
					return offlineThread{}, ErrResumeUnconfirmed
				}
			default:
			}
			return observed, nil
		case <-client.done:
			return offlineThread{}, client.failure()
		case <-ctx.Done():
			return offlineThread{}, ctx.Err()
		}
	}
}

func (s *OfflineSession) observeResume(ctx context.Context, ref OfflineLaunch, id uint64, proof resumeProof, prior *offlineContinuation) (offlineThread, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := s.session.transport
	var loaded struct {
		Data       []string
		NextCursor *string
	}
	if err := client.request(ctx, "thread/loaded/list", map[string]int{"limit": 2}, &loaded); err != nil {
		return offlineThread{}, err
	}
	if loaded.NextCursor != nil || len(loaded.Data) != 1 || loaded.Data[0] != prior.thread {
		return offlineThread{}, ErrResumeUnconfirmed
	}
	var result struct{ Thread offlineThread }
	if err := client.request(ctx, "thread/read", map[string]any{"threadId": prior.thread, "includeTurns": true}, &result); err != nil {
		return offlineThread{}, err
	}
	if result.Thread.ID != prior.thread || !result.Thread.matches(s.scope) || resumeDigest(ref, id, result.Thread) != proof {
		return offlineThread{}, ErrResumeUnconfirmed
	}
	return result.Thread, nil
}
