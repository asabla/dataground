package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/asabla/dataground/internal/authz"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

// WatchFollowup pins the independently reviewed input while the owner still
// has exclusive custody of the unused destination transport.
func (o *OfflineProcessOwner) WatchFollowup(target authz.FollowupTarget, writer FollowupObservationWriter) error {
	if !o.mu.TryLock() {
		return ErrCheckpoint
	}
	defer o.mu.Unlock()
	if writer == nil || !target.Valid() || target.CheckpointTarget != o.target || !o.route.Valid() || o.hostID != o.route.Destination ||
		o.retained == nil || o.observer != nil {
		return ErrCheckpoint
	}
	o.observer = &followupObserver{target: target, writer: writer}
	return nil
}

// A successful return must mean the exact observation has committed.
// Implementations must honor cancellation and accept an identical retry.
type FollowupObservationWriter interface {
	RecordFollowupObservation(context.Context, authz.FollowupTarget, authz.HostRoute, dgruntime.FollowupObservation) error
}

// ReconcileFollowup cannot launch a process or attach to a used transport.
func (v *OfflineVault) ReconcileFollowup(ctx context.Context, scope OfflineScope, target authz.FollowupTarget, credential []byte) (string, error) {
	if ctx == nil || v == nil || v.followup == nil || !target.Valid() || scope.target(target.CheckpointID) != target.CheckpointTarget || !canonicalParent(scope.WorkingDir) {
		return "", ErrCheckpoint
	}
	return v.followup.ReconcileFollowup(ctx, target, credential, scope.binding)
}

// ReconcileRecordedFollowup requires a separate grant. The original scope
// identifies the consumed checkpoint even when the entire scratch tree is
// gone. Never fall back to this method after workspace verification fails.
func (v *OfflineVault) ReconcileRecordedFollowup(ctx context.Context, scope OfflineScope, target authz.FollowupTarget, credential []byte) (string, error) {
	binding, err := v.historicalBinding(ctx, scope, target)
	if err != nil {
		return "", err
	}
	return v.followup.ReconcileRecordedFollowup(ctx, target, credential, binding)
}

// ReconcileRelocatedFollowup requires a witnessed destination loss and an
// independently authorized replacement placement. It never opens a workspace.
func (v *OfflineVault) ReconcileRelocatedFollowup(ctx context.Context, scope OfflineScope, target authz.FollowupTarget, credential []byte) (string, error) {
	binding, err := v.historicalBinding(ctx, scope, target)
	if err != nil {
		return "", err
	}
	return v.followup.ReconcileRelocatedFollowup(ctx, target, credential, binding)
}

func (v *OfflineVault) historicalBinding(ctx context.Context, scope OfflineScope, target authz.FollowupTarget) ([32]byte, error) {
	if ctx == nil || v == nil || v.followup == nil || !target.Valid() || scope.target(target.CheckpointID) != target.CheckpointTarget {
		return [32]byte{}, ErrCheckpoint
	}
	return scope.scopeDigest()
}

// The two directions of the relay run independently. Keep only the IDs
// needed to correlate one request and erase them after joining both sides.
type followupObserver struct {
	mu                   sync.Mutex
	target               authz.FollowupTarget
	writer               FollowupObservationWriter
	invalid              bool
	resume               resumeProof
	thread, turn, status string
	retired              []string
	request              uint64
}

func (w *followupObserver) resumed(thread offlineThread, proof resumeProof) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids, err := completedIDs(thread.Turns)
	if err != nil || len(ids) == 0 || w.thread != "" {
		w.invalid = true
		return
	}
	w.thread, w.retired, w.resume = thread.ID, ids, proof
}

func (w *followupObserver) sent(frame []byte) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.inspectRequest(frame)
	return !w.invalid
}

func (w *followupObserver) inspectRequest(frame []byte) {
	var msg wireMessage
	if json.Unmarshal(frame, &msg) != nil {
		w.invalid = true
		return
	}
	switch msg.Method {
	case "initialize", "initialized", "thread/resume":
		if w.thread != "" {
			w.invalid = true
		}
		return
	case "thread/read", "thread/loaded/list", "turn/interrupt":
		return
	case "turn/start":
	default:
		w.invalid = true
		return
	}
	var params struct {
		Input []struct {
			Text string `json:"text"`
			Type string `json:"type"`
		} `json:"input"`
		Thread string `json:"threadId"`
	}
	id, ok := numericID(msg.ID)
	if !ok || w.request != 0 || w.thread == "" || json.Unmarshal(msg.Params, &params) != nil ||
		params.Thread != w.thread || len(params.Input) != 1 || params.Input[0].Type != "text" ||
		sha256.Sum256([]byte(params.Input[0].Text)) != w.target.PromptDigest {
		w.invalid = true
		return
	}
	// The adapter writes canonical parameters. Reject hidden fields, duplicate
	// keys and alternate representations that could change native input.
	canonical, err := json.Marshal(map[string]any{"id": id, "method": "turn/start", "params": params})
	if err != nil || !bytes.Equal(canonical, frame) {
		w.invalid = true
		return
	}
	w.request = id
}

// encoding/json accepts repeated keys and case aliases. Neither may
// overwrite a conflicting request ID, turn ID or terminal status. Inspect
// only the protocol objects on the path to those fields.
func uniqueObservationFields(frame []byte, depth int) bool {
	if depth > 3 || !utf8.Valid(frame) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(frame))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		key = strings.ToLower(key)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return false
		}
		if (key == "params" || key == "result" || key == "turn") && !uniqueObservationFields(value, depth+1) {
			return false
		}
	}
	return true
}

// The relay has one native reader. Commit the first matching terminal frame
// before delivery, even if the worker has already closed its end of the pipe.
func (o *OfflineProcessOwner) captureResponse(ctx context.Context, frame []byte) error {
	w := o.observer
	evidence, err := w.received(frame, o.ref)
	if err != nil || evidence.Status == "" {
		return err
	}
	// A lost commit reply is safe to retry using the same evidence. The
	// database serializes this import with transfer and the worker's receipt.
	bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for range 2 {
		if bounded.Err() != nil {
			break
		}
		if err := w.writer.RecordFollowupObservation(bounded, w.target, o.route, evidence); err == nil && bounded.Err() == nil {
			return nil
		}
	}
	return ErrCheckpoint
}

func (w *followupObserver) received(frame []byte, ref OfflineLaunch) (dgruntime.FollowupObservation, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	prior := w.status
	w.inspectResponse(frame)
	if w.invalid {
		return dgruntime.FollowupObservation{}, ErrCheckpoint
	}
	if w.status == prior {
		return dgruntime.FollowupObservation{}, nil
	}
	return w.evidence(ref)
}

func (w *followupObserver) inspectResponse(frame []byte) {
	var msg wireMessage
	if json.Unmarshal(frame, &msg) != nil {
		w.invalid = true
		return
	}
	if id, ok := numericID(msg.ID); ok && w.request != 0 && id == w.request {
		var reply struct{ Turn struct{ ID string } }
		if !uniqueObservationFields(frame, 0) || w.turn != "" || msg.Method != "" || msg.Error != nil || len(msg.JSONRPC) != 0 || json.Unmarshal(msg.Result, &reply) != nil ||
			reply.Turn.ID == "" || len(reply.Turn.ID) > 256 || slices.Contains(w.retired, reply.Turn.ID) {
			w.invalid = true
			return
		}
		w.turn = reply.Turn.ID
		return
	}
	if msg.Method != "turn/completed" {
		return
	}
	var terminal struct {
		ThreadID string
		Turn     struct{ ID, Status string }
	}
	if !uniqueObservationFields(frame, 0) || w.turn == "" || w.status != "" || len(msg.ID) != 0 || msg.Error != nil || len(msg.Result) != 0 || len(msg.JSONRPC) != 0 ||
		json.Unmarshal(msg.Params, &terminal) != nil || terminal.ThreadID != w.thread || terminal.Turn.ID != w.turn {
		w.invalid = true
		return
	}
	if _, ok := nativeTurnCompletion(terminal.Turn.Status); !ok {
		w.invalid = true
		return
	}
	w.status = terminal.Turn.Status
}

// Called under the owner's lock once both relay goroutines have exited.
func (w *followupObserver) finish() {
	w.thread, w.turn, w.retired, w.writer = "", "", nil, nil
}

func (w *followupObserver) evidence(ref OfflineLaunch) (dgruntime.FollowupObservation, error) {
	if w.invalid || w.status == "" || w.resume == (resumeProof{}) || ref.Target != w.target.CheckpointTarget {
		return dgruntime.FollowupObservation{}, ErrCheckpoint
	}
	data, err := json.Marshal(struct {
		Launch       OfflineLaunch
		Target       authz.FollowupTarget
		Resume       resumeProof
		Request      uint64
		Turn, Status string
	}{ref, w.target, w.resume, w.request, w.turn, w.status})
	if err != nil {
		return dgruntime.FollowupObservation{}, ErrCheckpoint
	}
	obs := dgruntime.FollowupObservation{LaunchID: ref.AttemptID, Binding: ref.Binding, EvidenceDigest: sha256.Sum256(data), Status: w.status}
	if !obs.Valid() {
		return dgruntime.FollowupObservation{}, ErrCheckpoint
	}
	return obs, nil
}
