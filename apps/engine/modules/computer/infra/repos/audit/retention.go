//go:build darwin || linux

package audit

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/pkg/limit"
)

// stamp tells whether a file changed since it was last read.
type stamp struct {
	size     int64
	modified int64
}

func stampOf(info fs.FileInfo) stamp {
	return stamp{info.Size(), info.ModTime().UnixNano()}
}

type indexRecord struct {
	First *int64 `json:"first"`
	Last  *int64 `json:"last"`
	Count int    `json:"count"`
}

func indexBytes(index audit.Index) []byte {
	return fields.Marshal(indexRecord(index))
}

type indexed struct {
	stamp stamp
	index audit.Index
	// side is the side file as it was last found or made equal to index.
	side fs.FileInfo
}

// add counts one line of a segment into its index. The times are replaced, never
// written through: an earlier pass may still hold them.
func (k *indexed) add(line []byte) {
	// The side file is equal to it no longer.
	k.side = nil
	k.index.Count++
	at, ok := audit.Time(bytes.TrimSuffix(line, []byte{'\n'}))
	if !ok {
		return
	}
	if k.index.First == nil || at < *k.index.First {
		k.index.First = &at
	}
	if k.index.Last == nil || at > *k.index.Last {
		k.index.Last = &at
	}
}

// lines are the non-empty lines of a segment.
func lines(data []byte) [][]byte {
	return slices.DeleteFunc(bytes.Split(data, []byte{'\n'}), func(line []byte) bool { return len(line) == 0 })
}

// ownPrivate reports the judgement of open on a file found without opening it.
func ownPrivate(info fs.FileInfo) bool {
	return owned(info) && info.Mode().Perm() == 0o600
}

// settled reports that the side file of a segment is still the one known to be
// equal to its index.
func (r *Repo) settled(side string, known fs.FileInfo) bool {
	if known == nil {
		return false
	}
	info, err := os.Lstat(r.path(side))
	return err == nil && ownPrivate(info) && os.SameFile(known, info) && stampOf(known) == stampOf(info)
}

// index reads one segment's index, from memory while the segment is unchanged,
// and keeps the side file equal to it. found is the segment as this pass just
// saw it: while it and its side file are as they were left, neither is opened.
// Every call of a tool appends, and every append prunes, so a long log must not
// cost a reading of it each time. unwritten is why the side file could not be:
// the index is good without it.
func (r *Repo) index(name string, found fs.FileInfo) (kept audit.Retained, unwritten, err error) {
	side := name + ".index.json"
	if known, ok := r.indexes[name]; ok && known.stamp == stampOf(found) && r.settled(side, known.side) {
		return audit.Retained{
			Name:  name,
			Bytes: found.Size() + int64(len(indexBytes(known.index))),
			Index: known.index,
		}, nil, nil
	}
	file, info, err := r.open(name, os.O_RDONLY)
	if err != nil {
		return audit.Retained{}, nil, err
	}
	defer file.Close()
	kept = audit.Retained{
		Name:  name,
		Bytes: info.Size(),
	}
	if info.Size() > r.limits.SegmentBytes+audit.Slack {
		// Too large to be read: only its bytes are known.
		kept.Bytes += int64(len(indexBytes(kept.Index)))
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
			known.add(line)
		}
		r.indexes[name] = known
	}
	kept.Index = known.index
	serialized := indexBytes(known.index)
	kept.Bytes += int64(len(serialized))
	if previous, sideInfo, err := r.open(side, os.O_RDONLY); err == nil {
		var held []byte
		if sideInfo.Size() <= 1024 {
			held, _ = limit.Read(previous, 1024)
		}
		previous.Close()
		if bytes.Equal(held, serialized) {
			known.side = sideInfo
			r.indexes[name] = known
			return kept, nil, nil
		}
	}
	if err := r.replace(side, serialized); err != nil {
		return kept, err, nil
	}
	// Unseen, it is read again by the next pass.
	known.side, _ = os.Lstat(r.path(side))
	r.indexes[name] = known
	return kept, nil, nil
}

func (r *Repo) remove(name string) error {
	if err := os.Remove(r.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// PruneSegments deletes the segments and diagnostics past the window or the budgets.
func (r *Repo) PruneSegments() error {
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
		found, err := os.Lstat(r.path(name))
		if err != nil || !ownPrivate(found) {
			continue
		}
		segment, side, err := r.index(name, found)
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
