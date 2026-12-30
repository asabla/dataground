package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/asabla/dataground/internal/authz"
	dgruntime "github.com/asabla/dataground/internal/runtime"
)

// WatchFollowup pins the independently reviewed input while the owner still
// has exclusive custody of the unused destination transport.
func (o *OfflineProcessOwner) WatchFollowup(target authz.FollowupTarget) error {
	if !o.mu.TryLock() {
		return ErrCheckpoint
	}
	defer o.mu.Unlock()
	if !target.Valid() || target.CheckpointTarget != o.target || !o.route.Valid() || o.hostID != o.route.Destination ||
		o.retained == nil || o.observer != nil {
		return ErrCheckpoint
	}
	o.observer = &followupObserver{target: target}
	return nil
}

type FollowupObservationWriter interface {
	RecordFollowupObservation(context.Context, authz.FollowupTarget, authz.HostRoute, dgruntime.FollowupObservation) error
}

// Publish only after the relay and process have been joined. Losing the
// worker's pipe or observing process exit cannot supply a missing result.
func (o *OfflineProcessOwner) RecordFollowup(ctx context.Context, writer FollowupObservationWriter) error {
	if ctx == nil || writer == nil || !o.mu.TryLock() {
		return ErrCheckpoint
	}
	if o.observer == nil || !o.observer.observation.Valid() {
		o.mu.Unlock()
		return ErrCheckpoint
	}
	target, route, observation := o.observer.target, o.route, o.observer.observation
	o.mu.Unlock()
	return writer.RecordFollowupObservation(ctx, target, route, observation)
}

// ReconcileFollowup cannot launch a process or attach to a used transport.
func (v *OfflineVault) ReconcileFollowup(ctx context.Context, scope OfflineScope, target authz.FollowupTarget, credential []byte) (string, error) {
	if ctx == nil || v == nil || v.followup == nil || !target.Valid() || scope.target(target.CheckpointID) != target.CheckpointTarget || !canonicalParent(scope.WorkingDir) {
		return "", ErrCheckpoint
	}
	return v.followup.ReconcileFollowup(ctx, target, credential, scope.binding)
}

// The two directions of the relay run independently. Keep only the IDs
// needed to correlate one request and erase them after joining both sides.
type followupObserver struct {
	mu                   sync.Mutex
	target               authz.FollowupTarget
	observation          dgruntime.FollowupObservation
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

func (w *followupObserver) sent(frame []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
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

func (w *followupObserver) received(frame []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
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
func (w *followupObserver) finish(ref OfflineLaunch) {
	defer func() { w.thread, w.turn, w.retired = "", "", nil }()
	if w.invalid || w.status == "" || w.resume == (resumeProof{}) || ref.Target != w.target.CheckpointTarget {
		return
	}
	data, err := json.Marshal(struct {
		Launch       OfflineLaunch
		Target       authz.FollowupTarget
		Resume       resumeProof
		Request      uint64
		Turn, Status string
	}{ref, w.target, w.resume, w.request, w.turn, w.status})
	if err != nil {
		return
	}
	w.observation = dgruntime.FollowupObservation{LaunchID: ref.AttemptID, Binding: ref.Binding, EvidenceDigest: sha256.Sum256(data), Status: w.status}
}
