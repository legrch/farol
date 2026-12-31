package audit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// SnapshotQuery asks for the first page, or for the page at Cursor. Known is
// the revision the reader already holds.
type SnapshotQuery struct {
	Writer, Known, Cursor string
}

// SnapshotResult is one page: stored entries oldest first, what nobody could
// record and, where more follow, the cursor of the next page. Where Since is
// set, Entries are not the log but what the reader of that revision lacks of
// it, in its order: `[from,count]` for a run of the entries it holds that
// stand, and every other entry itself.
type SnapshotResult struct {
	Revision   string
	Names      string
	Unchanged  bool
	Since      string
	Entries    [][]byte
	Next       string
	Counters   []byte
	Corrupt    int64
	Incomplete bool
}

// Snapshot is one page of the retained log. It never prunes.
func (s *Service) Snapshot(ctx context.Context, query SnapshotQuery) (*SnapshotResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	if query.Cursor != "" {
		of, rest, _ := strings.Cut(query.Cursor, ":")
		at, since, _ := strings.Cut(rest, ":")
		offset, err := strconv.Atoi(at)
		for _, read := range s.held {
			of, size := read.revision == of, len(read.entries)
			if since != "" {
				of, size = of && read.since == since, len(read.delta)
			}
			if of && err == nil && offset > 0 && offset < size {
				return page(read, since, offset), nil
			}
		}
		return nil, errExpired
	}
	last := s.newest()
	read := s.take(query.Writer)
	// What is answered now is the newest, also where an earlier read is it.
	s.hold(read)
	if query.Known == read.revision {
		return &SnapshotResult{Revision: read.revision, Names: read.names, Unchanged: true}, nil
	}
	// An older revision, or one of another backend, is answered in full.
	if query.Known != "" && query.Known == last.revision {
		if delta := lacking(last, read); delta != nil {
			read.since, read.delta = last.revision, delta
			s.hold(read)
			return page(read, last.revision, 0), nil
		}
	}
	return page(read, "", 0), nil
}

// Snapshot is that of the log. The work of a call that only reads ends with its
// answer.
func (l *Lifetime) Snapshot(ctx context.Context, query SnapshotQuery) (*SnapshotResult, error) {
	return reading(ctx, l.calls, func(ctx context.Context) (*SnapshotResult, error) { return l.Log.Snapshot(ctx, query) })
}

// heldLimit is how many snapshots stay pageable: one per reader that may be in
// the middle of one.
const heldLimit = 4

// pageRoom is what a page's entries leave for the rest of its answer.
const pageRoom = audit.PageBytes - 8192

// mark is the state a snapshot for writer depends on, all but the time: the
// files of the log, the owner's index and the log's own counts. It is empty
// where the files cannot be told.
func (s *Service) mark(writer string, labels []audit.Label) string {
	files, ok := s.Repository.Mark(writer, s.Repository.Writer())
	if !ok {
		return ""
	}
	sum := sha256.Sum256(append([]byte(files), audit.Marshal(struct {
		Writer string
		Labels []audit.Label
		Own    audit.Counters
	}{writer, labels, s.own})...))
	return string(sum[:])
}

// hold keeps read as the newest of the reads that can be paged.
func (s *Service) hold(read held) {
	s.held = slices.DeleteFunc(s.held, func(each held) bool { return each.revision == read.revision })
	s.held = append(s.held, read)
	if len(s.held) > heldLimit {
		s.held = s.held[1:]
	}
}

// newest is the read answered last, the only one a delta builds on.
func (s *Service) newest() held {
	if len(s.held) == 0 {
		return held{}
	}
	return s.held[len(s.held)-1]
}

// take is the log as it is now, kept for its further pages. While the log is in
// the state of a held read, that read is it: no file is read and no entry is
// made again. A revision names one read of this backend, so that no other
// backend's reader is answered with a delta.
func (s *Service) take(writer string) held {
	labels, now := s.current(), s.Clock.Now().UnixMilli()
	// The state is told before the read and again after it: a read stands for a
	// state only where nothing changed while it was made.
	mark := s.mark(writer, labels)
	for _, each := range s.held {
		if mark != "" && each.mark == mark && each.from <= now && now < each.until {
			s.hold(each)
			return each
		}
	}
	read, last := s.read(labels, writer), s.newest()
	if read.Counters.RecentRejections == nil {
		read.Counters.RecentRejections = []audit.Rejection{}
	}
	out := held{rows: read.Entries, entries: written(read.Entries, last), counters: audit.Marshal(read.Counters),
		corrupt: read.Corrupt, incomplete: read.Incomplete, names: audit.Names(labels)}
	if mark != "" && now < read.Until && s.mark(writer, labels) == mark {
		out.mark, out.from, out.until = mark, now, read.Until
	}
	if last.revision != "" && alike(last, out) {
		out.revision, out.since, out.delta = last.revision, last.since, last.delta
	} else {
		s.reads++
		out.revision = s.Generation + "." + strconv.Itoa(s.reads)
	}
	s.hold(out)
	return out
}

// sent is what one entry costs on the pipe: the answer is encoded again there,
// which writes each of these characters as six bytes, and a separator follows.
func sent(entry []byte) int {
	size := len(entry) + 1
	for _, character := range []string{"<", ">", "&"} {
		size += 5 * bytes.Count(entry, []byte(character))
	}
	for _, separator := range []string{"\u2028", "\u2029"} {
		size += 3 * bytes.Count(entry, []byte(separator))
	}
	return size
}

// page is the part of read at offset: of its entries, or of its delta where the
// reader holds since.
func page(read held, since string, offset int) *SnapshotResult {
	entries := read.entries
	if since != "" {
		entries = read.delta
	}
	result := &SnapshotResult{Revision: read.revision, Names: read.names, Since: since, Counters: read.counters, Corrupt: read.corrupt, Incomplete: read.incomplete}
	size, end := 0, offset
	for end < len(entries) && (end == offset || size+sent(entries[end]) <= pageRoom) {
		size += sent(entries[end])
		end++
	}
	result.Entries = entries[offset:end]
	if end < len(entries) {
		result.Next = read.revision + ":" + strconv.Itoa(end) + ":" + since
	}
	return result
}
