//go:build darwin || linux

package audit

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// AppendEntries stores the lines of entries in order. A segment holds one day's
// entries, up to its size.
func (r *Repo) AppendEntries(entries []audit.Entry) (err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(entries) == 0 {
		return nil
	}
	if err := r.prepare(); err != nil {
		return err
	}
	var file *os.File
	var size int64
	// The segment's index while this batch extends it, so that the pass that
	// follows does not read the segment again for what was just written.
	var extended *indexed
	var expected int64
	settle := func() error {
		if file == nil {
			return nil
		}
		current := file
		file = nil
		err := r.sync(current)
		if extended != nil {
			// Anything else that reached the file is told by its size.
			if info, stated := current.Stat(); err == nil && stated == nil && info.Size() == expected {
				extended.stamp = stampOf(info)
				r.indexes[filepath.Base(current.Name())] = *extended
			}
			extended = nil
		}
		return errors.Join(err, current.Close())
	}
	defer func() { err = errors.Join(err, settle()) }()
	for _, entry := range entries {
		day := entry.At / audit.Day.Milliseconds()
		if r.segment != "" && day != r.segmentDay {
			if err := settle(); err != nil {
				return err
			}
			r.segment = ""
		}
		if file == nil {
			var before fs.FileInfo
			if file, size, before, err = r.openSegment(day); err != nil {
				return err
			}
			if known, ok := r.indexes[r.segment]; ok && known.stamp == stampOf(before) {
				extended, expected = &known, size
			}
			delete(r.indexes, r.segment)
		}
		line := audit.Line(entry)
		if err := r.write(file, line); err != nil {
			extended = nil
			return err
		}
		if extended != nil {
			extended.add(line)
			expected += int64(len(line))
		}
		if size += int64(len(line)); size >= r.limits.SegmentBytes {
			if err := settle(); err != nil {
				return err
			}
			r.segment = ""
		}
	}
	return nil
}

// openSegment opens the current segment for appending, beginning a new one where
// there is none or where something else grew it to its size: what is added past
// that could never be read. A record torn by an earlier failure is closed with a
// newline, so that it does not take the next one with it.
func (r *Repo) openSegment(day int64) (*os.File, int64, fs.FileInfo, error) {
	if r.segment == "" {
		r.segmentTime = max(r.now().UnixMilli(), r.segmentTime+1)
		r.segment, r.segmentDay = r.name(r.segmentTime)+".jsonl", day
	}
	file, info, err := r.open(r.segment, os.O_RDWR|os.O_APPEND|os.O_CREATE)
	if err != nil {
		return nil, 0, nil, err
	}
	size := info.Size()
	// Empty, it was just made, or an earlier batch failed before its name was
	// known to be on the disk.
	if size == 0 {
		if err := r.syncDirectory(r.directory); err != nil {
			return nil, 0, nil, errors.Join(err, file.Close())
		}
	}
	if size > 0 && size >= r.limits.SegmentBytes {
		if err := file.Close(); err != nil {
			return nil, 0, nil, err
		}
		r.segment = ""
		return r.openSegment(day)
	}
	if size > 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], size-1); err != nil {
			return nil, 0, nil, errors.Join(err, file.Close())
		}
		if last[0] != '\n' {
			if err := r.write(file, []byte{'\n'}); err != nil {
				return nil, 0, nil, errors.Join(err, file.Close())
			}
			size++
		}
	}
	return file, size, info, nil
}
