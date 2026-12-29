package workspace

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ReadHomeFile reads only the named file in a stopped, private fixture home.
// Checking each directory under the caller’s write fence rejects aliases to another
// native session or to a credential file elsewhere in the home.
func ReadHomeFile(ctx context.Context, parent, name string, limit int64) ([]byte, error) {
	if ctx == nil || !validSourcePath(name) || limit <= 0 || limit > MaximumSourceBytes {
		return nil, ErrSourceInvalid
	}
	home, dir, err := openParent(filepath.Join(parent, "home"))
	if err != nil {
		return nil, err
	}
	defer home.Close()
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil || info.Mode() != os.ModeDir|0700 {
		return nil, ErrSourceInvalid
	}
	d := ""
	for part := range strings.SplitSeq(path.Dir(name), "/") {
		d = path.Join(d, part)
		entry, err := home.Lstat(d)
		if err != nil || !entry.IsDir() || !safeCaptureInfo(entry) || !sameCaptureDevice(info, entry) {
			return nil, ErrSourceInvalid
		}
	}
	first, err := captureEntry(ctx, home, name, info, limit)
	if err != nil || first.kind != tar.TypeReg || first.executable {
		clear(first.content)
		return nil, ErrSourceInvalid
	}
	second, err := captureEntry(ctx, home, name, info, limit)
	defer clear(second.content)
	if err != nil || second.kind != tar.TypeReg || second.executable || !bytes.Equal(first.content, second.content) || ctx.Err() != nil {
		clear(first.content)
		return nil, ErrSourceInvalid
	}
	return first.content, nil
}

// InstallHomeFile creates a fresh home containing one authenticated file.
// Never merge with pre-existing credentials, configuration or native state.
func InstallHomeFile(ctx context.Context, parent, name string, content []byte) error {
	if ctx == nil || !validSourcePath(name) || len(content) == 0 || len(content) > MaximumSourceBytes {
		return ErrSourceInvalid
	}
	entries := map[string]sourceEntry{name: {name: name, kind: tar.TypeReg, content: content}}
	for d := path.Dir(name); d != "."; d = path.Dir(d) {
		entries[d] = sourceEntry{name: d, kind: tar.TypeDir}
	}
	snapshot, err := snapshotFromEntries(entries)
	if err != nil {
		return err
	}
	defer snapshot.Discard()
	_, err = snapshot.materialize(ctx, parent, "home")
	return err
}
