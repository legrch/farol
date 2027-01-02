//go:build darwin || linux

package audit

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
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
	audit.Read
}

// tail is the record a concurrent append completed after data was read: the
// same fragment, re-read through the same descriptor.
func (r *Repo) tail(file *os.File, data []byte, size int64) ([]byte, bool) {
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
func (r *Repo) segmentEntries(file *os.File, info fs.FileInfo, data []byte, labels []audit.Label) (read segmentRead) {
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

// readFile reads one file. It reports false for one that did not open or whose
// bytes did not come, which may go otherwise another time with the file as it
// is. What the file's own size or bytes settle stands.
func (r *Repo) readFile(name, fingerprint string, labels []audit.Label) (segmentRead, bool) {
	damaged := segmentRead{Read: audit.Read{Corrupt: 1}}
	file, info, err := r.open(name, os.O_RDONLY)
	if err != nil {
		return damaged, false
	}
	defer file.Close()
	if info.Size() > r.limits.SegmentBytes+audit.Slack {
		return damaged, true
	}
	segment := audit.Segment(name)
	if known, ok := r.reads[name]; segment && ok && known.stamp == stampOf(info) && known.labels == fingerprint {
		return known, true
	}
	data, err := content(file, info.Size())
	if err != nil {
		return damaged, false
	}
	if !segment {
		counters, ok := audit.ParseCounters(data)
		if !ok {
			return damaged, true
		}
		return segmentRead{
			before: -1,
			Read:   audit.Read{Counters: counters},
		}, true
	}
	read := r.segmentEntries(file, info, data, labels)
	// A read that saw damage at the tail is read again: it may have been an
	// append in flight.
	if !read.Incomplete {
		read.stamp, read.labels = stampOf(info), fingerprint
		r.reads[name] = read
	}
	return read, true
}

// listed reports that name is a file Read reads at now.
func (r *Repo) listed(name string, now int64, exclude []string) bool {
	if !audit.DiagnosticsFile(name) {
		return audit.Segment(name)
	}
	return !audit.Stale(name, now, r.limits) &&
		!slices.ContainsFunc(exclude, func(writer string) bool { return name == writer+".diagnostics.json" })
}

// FindMark tells the directory, and the files Read would read there, by their names
// and by what the filesystem says of each, without opening one. Read serves a
// segment of the same size and time of change from memory; a mark holds those
// and the file's identity, owner, mode and links besides, so that nothing Read
// would see anew leaves it as it was.
func (r *Repo) FindMark(exclude []string) *string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.validate(); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		value := "absent"
		return &value
	}
	names, err := r.entries()
	if err != nil {
		return nil
	}
	now := r.now().UnixMilli()
	sum := sha256.New()
	for _, name := range names {
		if !r.listed(name, now, exclude) {
			continue
		}
		var stat unix.Stat_t
		if unix.Lstat(r.path(name), &stat) != nil {
			return nil
		}
		fmt.Fprintln(sum, name, stat.Dev, stat.Ino, stat.Mode, stat.Uid, stat.Nlink, stat.Size, stat.Mtim, stat.Ctim)
	}
	value := string(sum.Sum(nil))
	return &value
}

// ReadEntries is the directory as it is now, without pruning it.
func (r *Repo) ReadEntries(p repoport.ReadEntriesParams) audit.Read {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out audit.Read
	if err := r.validate(); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			out.Until = math.MaxInt64
		} else {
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
	fingerprint := string(fields.Marshal(p.Labels))
	until, whole := int64(math.MaxInt64), true
	// Segment names are in the order of writing, so what follows the last
	// damage was written after it.
	cut := 0
	for _, name := range names {
		if !r.listed(name, now, p.Exclude) {
			continue
		}
		if audit.DiagnosticsFile(name) {
			until = min(until, audit.StaleFrom(name, r.limits))
		}
		read, opened := r.readFile(name, fingerprint, p.Labels)
		whole = whole && opened
		for n, entry := range read.Entries {
			if n == read.before {
				cut = len(out.Entries)
			}
			if entry.At >= cutoff {
				out.Entries = append(out.Entries, entry)
				until = min(until, r.limits.Leaves(entry.At))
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
	if whole && !out.Incomplete {
		out.Until = until
	}
	return out
}
