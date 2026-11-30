//go:build darwin

package mutation

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	auditCurrent = "audit.jsonl"
	// auditSlack is how far the current segment may pass 4 MiB with digest-only
	// entries once eight segments exist; beyond it an expiry is refused, never
	// deleted unrecorded.
	auditSlack = 1 << 20
)

var (
	errAuditCorrupt = errors.New("retention: audit log cannot be read")
	// errAuditFull means the audit log is at its bound with nothing expired: a
	// group that expires needs an entry first, so the pass stops.
	errAuditFull = errors.New("retention: audit log is full")
)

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
	// ids are the entries that verified: a retained entry whose id and every
	// member digest match its bytes, or a well-formed digest-only entry.
	ids []string
}

// verifyAuditEntry reports whether a decoded line is an intact entry. A visible
// id alone is not evidence: the id must be reproduced from the members' keys,
// sizes, mtimes and digests, and a retained member's bytes must match its digest
// and size. A digest-only entry is checked the same way, so a damaged key, size,
// mtime or digest makes it evidence of nothing.
func verifyAuditEntry(e auditEntry) bool {
	if e.Version != 1 || len(e.ID) != 64 || e.Written.IsZero() {
		return false
	}
	switch e.Event {
	case auditEvent:
		return e.Reason != "" && len(e.Group) == 0
	case auditExpired:
		if len(e.Group) == 0 {
			return false
		}
		for _, m := range e.Group {
			if !validRetainKey(m.Key) || len(m.SHA256) != 64 || m.Size < 1 {
				return false
			}
			if e.Retained {
				sum := sha256.Sum256(m.Raw)
				if hex.EncodeToString(sum[:]) != m.SHA256 || int64(len(m.Raw)) != m.Size {
					return false
				}
			} else if len(m.Raw) != 0 {
				return false
			}
		}
		return auditEntryID(e.Group) == e.ID
	}
	return false
}

// scanSegment reads one segment line by line, verifies every entry and makes the
// file durable before anything is skipped on its account. A torn tail (a final
// line without its newline, the mark of an interrupted append) is truncated at
// the last whole line; a damaged whole line is ignored, never trusted and never
// rewritten. The caller holds the retention directory exclusively.
func scanSegment(dir int, name string) (auditSegmentInfo, error) {
	info := auditSegmentInfo{name: name}
	fd, err := unix.Openat(dir, name, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return info, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	reader := bufio.NewReaderSize(f, 1<<20)
	var offset int64
	for {
		line, readErr := reader.ReadBytes('\n')
		if readErr == io.EOF {
			if len(line) > 0 {
				if err := f.Truncate(offset); err != nil {
					return info, err
				}
			}
			break
		}
		if readErr != nil {
			return info, readErr
		}
		offset += int64(len(line))
		var e auditEntry
		if json.Unmarshal(line, &e) == nil && verifyAuditEntry(e) {
			info.ids = append(info.ids, e.ID)
			if e.Written.After(info.newest) {
				info.newest = e.Written
			}
		}
	}
	info.size = offset
	if err := f.Sync(); err != nil {
		return info, err
	}
	return info, nil
}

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
			return nil, 0, errAuditCorrupt
		}
		out = append(out, info)
	}
	if hasCurrent {
		info, err := scanSegment(dir, auditCurrent)
		if err != nil {
			return nil, 0, errAuditCorrupt
		}
		out = append(out, info)
	}
	return out, next, nil
}

// auditAppend appends the entries that next yields, one at a time, so a large
// group is never held beside the others. A segment closes at 4 MiB, at most
// eight exist; with eight and none expired, or for an entry above 4 MiB, the
// entry is digest-only and the group is still deleted, until the current segment
// is 1 MiB past its bound, when the append is refused (errAuditFull). An id that
// already verified in any segment is skipped, because every segment was made
// durable by the scan. A short or failed append is cut back to the size before
// it, so the log never keeps a partial line. The log is fsynced before return.
func (p *retainer) auditAppend(next func() (auditLine, bool, error)) error {
	dir, err := ensureDir(p.ret, "audit", p.uid, p.device)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	segments, nextName, err := auditSegmentsOf(dir)
	if err != nil {
		return err
	}
	present := map[string]bool{}
	var current int64
	closed := 0
	for _, s := range segments {
		for _, id := range s.ids {
			present[id] = true
		}
		if s.name == auditCurrent {
			current = s.size
		} else {
			closed++
		}
	}
	var out *os.File
	var base int64
	open := func() error {
		if out != nil {
			return nil
		}
		fd, err := unix.Openat(dir, auditCurrent, unix.O_WRONLY|unix.O_APPEND|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
		if err != nil {
			return err
		}
		out = os.NewFile(uintptr(fd), auditCurrent)
		base = current
		return nil
	}
	closeOut := func() error {
		if out == nil {
			return nil
		}
		err := errors.Join(out.Sync(), out.Close())
		out = nil
		return err
	}
	rollback := func(cause error) error {
		if out != nil {
			_ = out.Truncate(base)
			_ = out.Sync()
			_ = out.Close()
			out = nil
		}
		return cause
	}
	for {
		line, ok, err := next()
		if err != nil {
			return rollback(err)
		}
		if !ok {
			break
		}
		if present[line.entry.ID] {
			continue
		}
		data := line.full
		if len(data) > auditSegment {
			data = line.short
		}
		if current > 0 && current+int64(len(data)) > auditSegment {
			if closed+1 >= auditSegments {
				data = line.short
				if current+int64(len(data)) > auditSegment+auditSlack {
					return rollback(errAuditFull)
				}
			} else {
				if err := closeOut(); err != nil {
					return err
				}
				if err := unix.Renameat(dir, auditCurrent, dir, "audit-"+strconv.Itoa(nextName)+".jsonl"); err != nil {
					return err
				}
				nextName++
				closed++
				current = 0
			}
		}
		if err := open(); err != nil {
			return rollback(err)
		}
		p.opt.fault("audit-append")
		if _, err := out.Write(data); err != nil {
			return rollback(err)
		}
		p.opt.fault("audit-written")
		present[line.entry.ID] = true
		current += int64(len(data))
	}
	if err := closeOut(); err != nil {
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

// sliceLines yields a fixed list of entries, for events and tests.
func sliceLines(lines []auditLine) func() (auditLine, bool, error) {
	n := 0
	return func() (auditLine, bool, error) {
		if n == len(lines) {
			return auditLine{}, false, nil
		}
		n++
		return lines[n-1], true, nil
	}
}

// expire appends the full bytes of every group that expires at this pass to the
// audit log, durably, before anything is deleted, one group at a time. A retried
// pass appends nothing twice, because an entry is identified by the digest of its
// keys and bytes and counts only once it verified. Only groups that expire need
// the log: with none, it is not touched; when it cannot take them (unreadable,
// full or failing), those groups are held back with the code in the report and the
// settled groups still go. A record that changed since it was read aborts the pass.
func (p *retainer) expire(set *retainSet, plan retentionPlan, rep *RetainReport) (retentionPlan, error) {
	groups := make([]retentionGroup, 0, len(plan.groups))
	for _, g := range plan.groups {
		if g.expire {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		return plan, nil
	}
	n := 0
	err := p.auditAppend(func() (auditLine, bool, error) {
		if n == len(groups) {
			return auditLine{}, false, nil
		}
		g := groups[n]
		n++
		keys := slices.Clone(g.keys)
		sizes := make([]int64, len(keys))
		mtimes := make([]time.Time, len(keys))
		raws := make([][]byte, len(keys))
		for i, key := range keys {
			s := set.snap[key]
			raw, err := p.readRecord(p.d.dir, key, s)
			if err != nil || sha256.Sum256(raw) != set.infos[key].sum {
				return auditLine{}, false, errRetainAbort
			}
			sizes[i], mtimes[i], raws[i] = s.Size, time.Unix(s.Mtim.Unix()), raw
		}
		entry, full := newAuditEntry(p.trust.now, keys, sizes, mtimes, raws)
		_, short := entry.digestOnly()
		return auditLine{entry: entry, full: full, short: short}, true, nil
	})
	switch {
	case err == nil:
		return plan, nil
	case errors.Is(err, errRetainAbort):
		return plan, err
	}
	// The log cannot take an expiry: those groups wait, the rest go.
	rep.Err = "RETENTION_AUDIT_UNAVAILABLE"
	if errors.Is(err, errAuditFull) {
		rep.Err = "RETENTION_AUDIT_FULL"
	}
	held := plan
	held.groups = slices.DeleteFunc(slices.Clone(plan.groups), func(g retentionGroup) bool { return g.expire })
	return held, nil
}
