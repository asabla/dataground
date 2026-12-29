package workspace

import (
	"bytes"
	"context"
	"encoding/binary"
)

const maximumCheckpointMetadata = 4096
const MaximumCheckpointBytes = 4 + maximumCheckpointMetadata + MaximumArchiveBytes

// CheckpointFrame pairs opaque continuation metadata with the exact source
// archive. Callers must encrypt the buffer and clear it after use.
func (snapshot *Snapshot) CheckpointFrame(ctx context.Context, metadata []byte) ([]byte, error) {
	return snapshot.CheckpointFrameWithPrefix(ctx, metadata, nil)
}

// CheckpointFrameWithPrefix counts additional startup files against the
// existing archive limit. The prefix is released with the archive.
func (snapshot *Snapshot) CheckpointFrameWithPrefix(ctx context.Context, metadata, prefix []byte) ([]byte, error) {
	if snapshot == nil || len(prefix) > MaximumArchiveBytes-len(snapshot.archive) || len(metadata) == 0 || len(metadata) > maximumCheckpointMetadata {
		return nil, ErrSourceInvalid
	}
	var frame bytes.Buffer
	frame.Grow(4 + len(metadata) + len(prefix) + len(snapshot.archive))
	frame.Write(binary.BigEndian.AppendUint32(nil, uint32(len(metadata))))
	frame.Write(metadata)
	frame.Write(prefix)
	if err := snapshot.WriteArchive(ctx, &frame); err != nil {
		clear(frame.Bytes())
		return nil, err
	}
	return frame.Bytes(), nil
}

// SplitCheckpoint returns bounded views of an authenticated frame. The caller
// must inspect the archive against the trusted digest before installation.
func SplitCheckpoint(data []byte) (metadata, archive []byte, err error) {
	if len(data) < 4 {
		return nil, nil, ErrSourceInvalid
	}
	n := binary.BigEndian.Uint32(data)
	if n == 0 || n > maximumCheckpointMetadata || int(n) >= len(data)-4 || len(data)-4-int(n) > MaximumArchiveBytes {
		return nil, nil, ErrSourceInvalid
	}
	return data[4 : 4+n : 4+n], data[4+n:], nil
}
