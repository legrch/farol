//go:build darwin || linux

package audit

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/audit"
)

// abandoned is how long a segment stays unwritten before an unterminated last
// line of it is a torn one: no append takes this long.
const abandoned = time.Minute

// segmentRead is one segment as it was read under one owner index.
type segmentRead struct {
	stamp  stamp
	labels string
	// before is how many entries precede the last damaged line, -1 without one.
	before int
	repo.AuditRead
}

// tail is the record a concurrent append completed after data was read: the
// same fragment, re-read through the same descriptor.
func (r *Repository) tail(file *os.File, data []byte, size int64) ([]byte, bool) {
	after, err := file.Stat()
	if err != nil {
		return nil, false
	}
	offset, length, ok := audit.Growing(data, size, after.Size(), r.limits)
	if !ok {
		return nil, false
	}
	again := make([]byte, length)
	read, _ := file.ReadAt(again, int64(offset))
	return audit.Completed(again[:read], data[offset:], length)
}

// segmentEntries reads one segment. Only an unterminated last fragment of a
// segment just written can be an append still in flight; every other line that
// does not read is damage.
func (r *Repository) segmentEntries(file *os.File, info fs.FileInfo, data []byte, labels []audit.Label) (read segmentRead) {
	completed := false
	read.before = -1
	if record, ok := r.tail(file, data, info.Size()); ok {
		_, completed = audit.Stored(record, labels)
	}
	split := bytes.Split(data, []byte{'\n'})
	for n, line := range split {
		if len(line) == 0 {
			continue
		}
		entry, ok := audit.Stored(line, labels)
		switch {
		case ok:
			read.Entries = append(read.Entries, entry)
			continue
		case n < len(split)-1 || !completed && r.now().Sub(info.ModTime()) > abandoned:
			read.Corrupt++
		case !completed:
			read.Counters.WriteFailures++
			read.Incomplete = true
		default:
			continue
		}
		read.before = len(read.Entries)
	}
	return read
}

func (r *Repository) readFile(name, fingerprint string, labels []audit.Label) segmentRead {
	damaged := segmentRead{AuditRead: repo.AuditRead{Corrupt: 1}}
	file, info, err := r.open(name, os.O_RDONLY)
	if err != nil {
		return damaged
	}
	defer file.Close()
	if info.Size() > r.limits.SegmentBytes+audit.Slack {
		return damaged
	}
	segment := audit.Segment(name)
	if known, ok := r.reads[name]; segment && ok && known.stamp == stampOf(info) && known.labels == fingerprint {
		return known
	}
	data, err := content(file, info.Size())
	if err != nil {
		return damaged
	}
	if !segment {
		counters, ok := audit.ParseCounters(data)
		if !ok {
			return damaged
		}
		return segmentRead{before: -1, AuditRead: repo.AuditRead{Counters: counters}}
	}
	read := r.segmentEntries(file, info, data, labels)
	// A read that saw damage at the tail is read again: it may have been an
	// append in flight.
	if !read.Incomplete {
		read.stamp, read.labels = stampOf(info), fingerprint
		r.reads[name] = read
	}
	return read
}

// Read is the directory as it is now, without pruning it.
func (r *Repository) Read(labels []audit.Label, exclude ...string) repo.AuditRead {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out repo.AuditRead
	if err := r.validate(); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			out.Corrupt++
		}
		return out
	}
	names, err := r.entries()
	if err != nil {
		out.Corrupt++
		return out
	}
	now := r.now().UnixMilli()
	cutoff := r.limits.Cutoff(now)
	fingerprint := string(audit.Marshal(labels))
	// Segment names are in the order of writing, so what follows the last
	// damage was written after it.
	cut := 0
	for _, name := range names {
		if !audit.Segment(name) && !audit.DiagnosticsFile(name) {
			continue
		}
		if audit.DiagnosticsFile(name) && (audit.Stale(name, now, r.limits) ||
			slices.ContainsFunc(exclude, func(writer string) bool { return name == writer+".diagnostics.json" })) {
			continue
		}
		read := r.readFile(name, fingerprint, labels)
		for n, entry := range read.Entries {
			if n == read.before {
				cut = len(out.Entries)
			}
			if entry.At >= cutoff {
				out.Entries = append(out.Entries, entry)
			}
		}
		// A segment that did not read at all is damage with nothing before it.
		if audit.Segment(name) && read.before == len(read.Entries) {
			cut = len(out.Entries)
		}
		out.Counters.Add(read.Counters)
		out.Corrupt += read.Corrupt
		out.Incomplete = out.Incomplete || read.Incomplete
	}
	if out.Corrupt > 0 || out.Incomplete {
		out.Undamaged = audit.Undamaged(out.Entries, cut)
	}
	return out
}
