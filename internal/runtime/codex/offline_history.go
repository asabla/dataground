package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/asabla/dataground/internal/workspace"
)

const maximumRolloutBytes = 8 << 20

var rolloutName = regexp.MustCompile(`^sessions/([0-9]{4})/([0-9]{2})/([0-9]{2})/rollout-([0-9]{4}-[0-9]{2}-[0-9]{2})T[0-9]{2}-[0-9]{2}-[0-9]{2}-([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\.jsonl$`)

type rolloutReceipt struct {
	Name   string
	Digest [32]byte
}

type nativeRollout struct {
	name string
	data []byte
}

func (f nativeRollout) thread() string {
	parts := rolloutName.FindStringSubmatch(f.name)
	if parts == nil || strings.Join(parts[1:4], "-") != parts[4] {
		return ""
	}
	return parts[5]
}

// Only the pinned fixture's JSONL rollout is portable. The home also contains
// databases, configuration, logs and potentially credentials. Never walk it.
func (f nativeRollout) valid(scope OfflineScope) bool {
	id := f.thread()
	if id == "" || len(f.data) == 0 || len(f.data) > maximumRolloutBytes || f.data[len(f.data)-1] != '\n' {
		return false
	}
	first, rest, _ := bytes.Cut(f.data, []byte{'\n'})
	var header struct {
		Type    string
		Payload struct {
			ID, CWD  string
			Version  string `json:"cli_version"`
			Provider string `json:"model_provider"`
		}
	}
	if json.Unmarshal(first, &header) != nil || header.Type != "session_meta" || header.Payload.ID != id || header.Payload.CWD != scope.WorkingDir || header.Payload.Version != "0.117.0" || header.Payload.Provider != offlineProvider || len(rest) == 0 {
		return false
	}
	for len(rest) > 0 {
		line, tail, _ := bytes.Cut(rest, []byte{'\n'})
		var record struct{ Type string }
		if json.Unmarshal(line, &record) != nil || record.Type == "" || record.Type == "session_meta" {
			return false
		}
		rest = tail
	}
	return true
}

func (s *offlineContinuation) historyPrefix(ctx context.Context) ([]byte, *rolloutReceipt, error) {
	parent := filepath.Dir(s.scope.WorkingDir)
	name, ok := strings.CutPrefix(s.rollout, filepath.Join(parent, "home")+"/")
	file := nativeRollout{name: name}
	if !ok || s.thread == "" || file.thread() != s.thread {
		return nil, nil, ErrCheckpoint
	}
	data, err := workspace.ReadHomeFile(ctx, parent, name, maximumRolloutBytes)
	if err != nil {
		return nil, nil, ErrCheckpoint
	}
	defer clear(data)
	file.data = data
	if !file.valid(s.scope) {
		return nil, nil, ErrCheckpoint
	}
	prefix := make([]byte, 0, 4+len(name)+1+len(data))
	prefix = binary.BigEndian.AppendUint32(prefix, uint32(len(data)))
	prefix = append(prefix, name...)
	prefix = append(prefix, 0)
	prefix = append(prefix, data...)
	return prefix, &rolloutReceipt{Name: name, Digest: sha256.Sum256(data)}, nil
}

func (s OfflineScope) splitRollout(frame []byte) (nativeRollout, []byte, error) {
	if len(frame) < 4 {
		return nativeRollout{}, nil, ErrCheckpoint
	}
	size := binary.BigEndian.Uint32(frame)
	name, body, ok := bytes.Cut(frame[4:], []byte{0})
	if !ok || len(name) > 128 || size > maximumRolloutBytes || int(size) >= len(body) {
		return nativeRollout{}, nil, ErrCheckpoint
	}
	file := nativeRollout{name: string(name), data: body[:size]}
	if !file.valid(s) {
		return nativeRollout{}, nil, ErrCheckpoint
	}
	return file, body[size:], nil
}

// Recheck the file after the launcher handoff and before any native request.
func (c savedContinuation) validRollout(ctx context.Context, scope OfflineScope, required bool) bool {
	if !required || c.Rollout == nil {
		return !required && c.Rollout == nil
	}
	file := nativeRollout{name: c.Rollout.Name}
	if file.thread() != c.Thread {
		return false
	}
	data, err := workspace.ReadHomeFile(ctx, filepath.Dir(scope.WorkingDir), file.name, maximumRolloutBytes)
	defer clear(data)
	return err == nil && sha256.Sum256(data) == c.Rollout.Digest
}
