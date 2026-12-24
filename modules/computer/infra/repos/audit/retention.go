//go:build darwin || linux

package audit

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/legrch/farol/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/limit"
)

// stamp tells whether a file changed since it was last read.
type stamp struct {
	size, modified int64
}

func stampOf(info fs.FileInfo) stamp { return stamp{info.Size(), info.ModTime().UnixNano()} }

type indexed struct {
	stamp stamp
	index audit.Index
}

// lines are the non-empty lines of a segment.
func lines(data []byte) [][]byte {
	return slices.DeleteFunc(bytes.Split(data, []byte{'\n'}), func(line []byte) bool { return len(line) == 0 })
}

// index reads one segment's index, from memory while the segment is unchanged,
// and keeps the side file equal to it. unwritten is why the side file could not
// be: the index is good without it.
func (r *Repository) index(name string) (kept audit.Retained, unwritten, err error) {
	file, info, err := r.open(name, os.O_RDONLY)
	if err != nil {
		return audit.Retained{}, nil, err
	}
	defer file.Close()
	kept = audit.Retained{Name: name, Size: info.Size()}
	if info.Size() > r.limits.SegmentBytes+audit.Slack {
		// Too large to be read: only its bytes are known.
		return kept, nil, nil
	}
	known, ok := r.indexes[name]
	if !ok || known.stamp != stampOf(info) {
		data, err := r.load(file, info.Size())
		if err != nil {
			// It may read well another time, so it is not ordered as holding
			// nothing: this pass deletes nothing.
			return audit.Retained{}, nil, err
		}
		known = indexed{stamp: stampOf(info)}
		for _, line := range lines(data) {
			known.index.Count++
			at, ok := audit.Time(line)
			if !ok {
				continue
			}
			if known.index.First == nil || at < *known.index.First {
				known.index.First = &at
			}
			if known.index.Last == nil || at > *known.index.Last {
				known.index.Last = &at
			}
		}
		r.indexes[name] = known
	}
	kept.Index = known.index
	side, serialized := name+".index.json", audit.Marshal(known.index)
	if previous, sideInfo, err := r.open(side, os.O_RDONLY); err == nil {
		var held []byte
		if sideInfo.Size() <= 1024 {
			held, _ = limit.Read(previous, 1024)
		}
		previous.Close()
		if bytes.Equal(held, serialized) {
			return kept, nil, nil
		}
	}
	return kept, r.replace(side, serialized), nil
}

func (r *Repository) remove(name string) error {
	if err := os.Remove(r.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Prune deletes the segments and diagnostics past the window or the budgets.
func (r *Repository) Prune() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.prepare(); err != nil {
		return err
	}
	names, err := r.entries()
	if err != nil {
		return err
	}
	slices.Reverse(names)
	// What could not be done without stopping the pass.
	var failed []error
	// A crash leaves the temporary file of a replacement behind.
	for _, name := range names {
		if !strings.HasSuffix(name, ".tmp") {
			continue
		}
		if info, err := os.Lstat(r.path(name)); err == nil && owned(info) && r.now().Sub(info.ModTime()) > audit.Day {
			failed = append(failed, r.remove(name))
		}
	}
	var segments []audit.Retained
	for _, name := range names {
		if !audit.Segment(name) {
			continue
		}
		// Not private: readers count it, and it stays. Its mode may not even
		// let it be opened.
		if info, err := os.Lstat(r.path(name)); err != nil || !owned(info) || info.Mode().Perm() != 0o600 {
			continue
		}
		segment, side, err := r.index(name)
		if errors.Is(err, errFile) {
			// It stopped being private since.
			continue
		}
		if err != nil {
			return err
		}
		// A full disk refuses a side file, and only deleting frees it.
		failed = append(failed, side)
		segments = append(segments, segment)
	}
	audit.Order(segments)
	now := r.now().UnixMilli()
	for _, name := range audit.Doomed(segments, now, r.limits) {
		if err := errors.Join(r.remove(name), r.remove(name+".index.json")); err != nil {
			return err
		}
		delete(r.indexes, name)
		delete(r.reads, name)
		if name == r.segment {
			r.segment = ""
		}
	}
	// Diagnostics have their own small bound; old processes cannot grow them.
	var total int64
	for _, name := range names {
		if !audit.DiagnosticsFile(name) {
			continue
		}
		info, err := os.Lstat(r.path(name))
		if err != nil || !owned(info) {
			continue
		}
		total += info.Size()
		if audit.Expired(name, total, now, r.limits) {
			if err := r.remove(name); err != nil {
				return err
			}
		}
	}
	return errors.Join(failed...)
}
