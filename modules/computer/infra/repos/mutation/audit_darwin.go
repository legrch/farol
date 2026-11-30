//go:build darwin

package mutation

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const auditCurrent = "audit.jsonl"

// auditLine is one entry to append: the full line and its digest-only form.
type auditLine struct {
	entry auditEntry
	full  []byte
	short []byte
}

// auditSegmentName returns the number of a closed segment name, or false.
func auditSegmentName(name string) (int, bool) {
	n, ok := strings.CutPrefix(name, "audit-")
	if !ok {
		return 0, false
	}
	n, ok = strings.CutSuffix(n, ".jsonl")
	if !ok {
		return 0, false
	}
	v, err := strconv.Atoi(n)
	return v, err == nil && v > 0 && strconv.Itoa(v) == n
}

type auditSegmentInfo struct {
	name   string
	size   int64
	newest time.Time
	ids    []string
}

// scanSegment reads one segment line by line. A line that is not an entry
// refuses the whole log: nothing is appended to a file whose content is unknown.
func scanSegment(dir int, name string) (auditSegmentInfo, error) {
	info := auditSegmentInfo{name: name}
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return info, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return info, err
	}
	info.size = st.Size()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), 2*auditSegment)
	for scanner.Scan() {
		// Only the header is read: the raw bytes of an entry are never needed here.
		var e struct {
			Version int       `json:"version"`
			ID      string    `json:"id"`
			Written time.Time `json:"written"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil || e.ID == "" || e.Version != 1 {
			return info, errAuditCorrupt
		}
		info.ids = append(info.ids, e.ID)
		if e.Written.After(info.newest) {
			info.newest = e.Written
		}
	}
	return info, scanner.Err()
}

var errAuditCorrupt = errors.New("retention: audit log is not a log of entries")

// auditSegmentsOf lists the log's files, current last.
func auditSegmentsOf(dir int) ([]auditSegmentInfo, int, error) {
	names, err := readNames(dir)
	if err != nil {
		return nil, 0, err
	}
	type numbered struct {
		n    int
		name string
	}
	var closed []numbered
	var hasCurrent bool
	for _, name := range names {
		if name == auditCurrent {
			hasCurrent = true
		} else if n, ok := auditSegmentName(name); ok {
			closed = append(closed, numbered{n, name})
		}
	}
	slices.SortFunc(closed, func(a, b numbered) int { return a.n - b.n })
	next := 1
	if len(closed) > 0 {
		next = closed[len(closed)-1].n + 1
	}
	var out []auditSegmentInfo
	for _, c := range closed {
		info, err := scanSegment(dir, c.name)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, info)
	}
	if hasCurrent {
		info, err := scanSegment(dir, auditCurrent)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, info)
	}
	return out, next, nil
}

// auditAppend appends entries to the log, durably, skipping an id that is
// already present. A segment closes at 4 MiB; with eight segments and none
// expired, or for an entry above 4 MiB, the entry is digest-only and the group
// is still deleted. Nothing already written is discarded here.
func (p *retainer) auditAppend(lines []auditLine) error {
	if len(lines) == 0 {
		return nil
	}
	dir, err := ensureDir(p.ret, "audit", p.uid, p.device)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	segments, next, err := auditSegmentsOf(dir)
	if err != nil {
		return err
	}
	present := map[string]bool{}
	for _, s := range segments {
		for _, id := range s.ids {
			present[id] = true
		}
	}
	var current int64
	closed := 0
	for _, s := range segments {
		if s.name == auditCurrent {
			current = s.size
		} else {
			closed++
		}
	}
	var batch bytes.Buffer
	flush := func() error {
		if batch.Len() == 0 {
			return nil
		}
		fd, err := unix.Openat(dir, auditCurrent, unix.O_WRONLY|unix.O_APPEND|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
		if err != nil {
			return err
		}
		f := os.NewFile(uintptr(fd), auditCurrent)
		p.opt.fault("audit-append")
		_, writeErr := f.Write(batch.Bytes())
		p.opt.fault("audit-written")
		syncErr := f.Sync()
		closeErr := f.Close()
		batch.Reset()
		return errors.Join(writeErr, syncErr, closeErr)
	}
	for _, line := range lines {
		if present[line.entry.ID] {
			continue
		}
		present[line.entry.ID] = true
		data := line.full
		if len(data) > auditSegment {
			data = line.short
		}
		if current > 0 && current+int64(len(data)) > auditSegment {
			if closed+1 >= auditSegments {
				// Eight segments, none expired: the entry is digest-only and
				// goes into the current segment, which may pass 4 MiB by it.
				data = line.short
			} else {
				if err := flush(); err != nil {
					return err
				}
				if err := unix.Renameat(dir, auditCurrent, dir, "audit-"+strconv.Itoa(next)+".jsonl"); err != nil {
					return err
				}
				next++
				closed++
				current = 0
			}
		}
		batch.Write(data)
		current += int64(len(data))
	}
	if err := flush(); err != nil {
		return err
	}
	return unix.Fsync(dir)
}

// auditPurge deletes the segments whose newest entry is older than 180 days.
// A younger segment is never touched, whatever the bound.
func (p *retainer) auditPurge(ctx context.Context, now time.Time) error {
	dir, err := openPrivateDir(p.ret, "audit", p.uid, p.device)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	defer unix.Close(dir)
	segments, _, err := auditSegmentsOf(dir)
	if err != nil {
		return err
	}
	for _, s := range segments {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if s.newest.IsZero() || now.Sub(s.newest) <= auditKeep {
			continue
		}
		if err := unix.Unlinkat(dir, s.name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			return err
		}
	}
	return unix.Fsync(dir)
}

// expire appends the full bytes of every group that expires at this pass to the
// audit log, durably, before anything is deleted. A retried pass appends nothing
// twice, because an entry is identified by the digest of its keys and bytes.
func (p *retainer) expire(set *retainSet, plan retentionPlan) error {
	var lines []auditLine
	for _, g := range plan.groups {
		if !g.expire {
			continue
		}
		keys := slices.Clone(g.keys)
		sizes := make([]int64, len(keys))
		mtimes := make([]time.Time, len(keys))
		raws := make([][]byte, len(keys))
		for n, key := range keys {
			s := set.snap[key]
			raw, err := p.readRecord(p.d.dir, key, s)
			if err != nil || sha256.Sum256(raw) != set.infos[key].sum {
				return errRetainAbort
			}
			sizes[n], mtimes[n], raws[n] = s.Size, time.Unix(s.Mtim.Unix()), raw
		}
		entry, full := newAuditEntry(p.trust.now, keys, sizes, mtimes, raws)
		_, short := entry.digestOnly()
		lines = append(lines, auditLine{entry: entry, full: full, short: short})
	}
	if err := p.auditAppend(lines); err != nil {
		return errRetainAbort
	}
	return nil
}
