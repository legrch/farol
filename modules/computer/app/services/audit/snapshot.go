package audit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/audit"
)

// heldLimit is how many snapshots stay pageable: one per reader that may be in
// the middle of one.
const heldLimit = 4

// pageRoom is what a page's entries leave for the rest of its answer.
const pageRoom = audit.PageBytes - 8192

// held is one read of the log, kept so that its pages agree with each other.
type held struct {
	revision   string
	entries    [][]byte
	counters   audit.Counters
	corrupt    int64
	incomplete bool
}

// SnapshotQuery asks for the first page, or for the page at Cursor. Known is
// the revision the reader already holds.
type SnapshotQuery struct {
	Writer, Known, Cursor string
}

// SnapshotResult is one page: stored entries oldest first, what nobody could
// record and, where more follow, the cursor of the next page.
type SnapshotResult struct {
	Revision   string
	Unchanged  bool
	Entries    [][]byte
	Next       string
	Counters   []byte
	Corrupt    int64
	Incomplete bool
}

func revision(read held) string {
	sum := sha256.Sum256(audit.Marshal(struct {
		Counters   audit.Counters
		Corrupt    int64
		Incomplete bool
	}{read.counters, read.corrupt, read.incomplete}))
	for _, entry := range read.entries {
		sum = sha256.Sum256(append(sum[:], entry...))
	}
	return hex.EncodeToString(sum[:])
}

// take reads the log and keeps it for its further pages.
func (s *Service) take(writer string) held {
	read := s.read(s.current(), writer)
	out := held{counters: read.Counters, corrupt: read.Corrupt, incomplete: read.Incomplete, entries: make([][]byte, len(read.Entries))}
	if out.counters.RecentRejections == nil {
		out.counters.RecentRejections = []audit.Rejection{}
	}
	for n, entry := range read.Entries {
		out.entries[n] = audit.Marshal(entry)
	}
	out.revision = revision(out)
	for n, each := range s.held {
		if each.revision == out.revision {
			s.held = append(s.held[:n], s.held[n+1:]...)
			break
		}
	}
	s.held = append(s.held, out)
	if len(s.held) > heldLimit {
		s.held = s.held[1:]
	}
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

func page(read held, offset int) *SnapshotResult {
	result := &SnapshotResult{Revision: read.revision, Counters: audit.Marshal(read.counters), Corrupt: read.corrupt, Incomplete: read.incomplete}
	size, end := 0, offset
	for end < len(read.entries) && (end == offset || size+sent(read.entries[end]) <= pageRoom) {
		size += sent(read.entries[end])
		end++
	}
	result.Entries = read.entries[offset:end]
	if end < len(read.entries) {
		result.Next = read.revision + ":" + strconv.Itoa(end)
	}
	return result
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
		of, at, _ := strings.Cut(query.Cursor, ":")
		offset, err := strconv.Atoi(at)
		for _, read := range s.held {
			if read.revision == of && err == nil && offset > 0 && offset < len(read.entries) {
				return page(read, offset), nil
			}
		}
		return nil, ErrExpired
	}
	read := s.take(query.Writer)
	if query.Known == read.revision {
		return &SnapshotResult{Revision: read.revision, Unchanged: true}, nil
	}
	return page(read, 0), nil
}

// RetainedQuery asks for the whole log under Labels, without the stored counts
// of Writer, whose owner holds newer ones.
type RetainedQuery struct {
	Writer string
	Labels []audit.Label
}

// RetainedResult is the retained log: its settled entries, what nobody could
// record and whether the read lost anything.
type RetainedResult struct{ Read repo.AuditRead }

// Retained reads the log once for a reader that names the workspaces itself. It
// keeps no page and never prunes.
func (s *Service) Retained(ctx context.Context, query RetainedQuery) (*RetainedResult, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	return &RetainedResult{Read: s.read(query.Labels, query.Writer)}, nil
}
