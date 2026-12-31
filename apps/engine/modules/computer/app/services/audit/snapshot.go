package audit

import (
	"context"
	"crypto/sha256"
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// SnapshotQuery asks for the first page, or for the page at Cursor. Known is
// the revision the reader already holds.
type SnapshotQuery struct {
	Writer, Known, Cursor string
}

// Snapshot is one page of the retained log. It never prunes.
func (s *Service) Snapshot(ctx context.Context, query SnapshotQuery) (*audit.Page, error) {
	if err := s.open(); err != nil {
		return nil, err
	}
	if err := ready(ctx); err != nil {
		return nil, err
	}
	s.Gate.Lock()
	defer s.Gate.Unlock()
	if query.Cursor != "" {
		if page, held := audit.Further(s.held, query.Cursor); held {
			return page, nil
		}
		return nil, errExpired
	}
	last := s.newest()
	read := s.take(query.Writer)
	// What is answered now is the newest, also where an earlier read is it.
	s.hold(read)
	if query.Known == read.Revision {
		return &audit.Page{Revision: read.Revision, Names: read.Names, Unchanged: true}, nil
	}
	// An older revision, or one of another backend, is answered in full.
	if query.Known != "" && query.Known == last.Revision {
		if delta := audit.Lacking(last, read); delta != nil {
			read.Since, read.Delta = last.Revision, delta
			s.hold(read)
			return read.Page(last.Revision, 0), nil
		}
	}
	return read.Page("", 0), nil
}

// Snapshot is that of the log. The work of a call that only reads ends with its
// answer.
func (l *Lifetime) Snapshot(ctx context.Context, query SnapshotQuery) (*audit.Page, error) {
	return reading(ctx, l.calls, func(ctx context.Context) (*audit.Page, error) { return l.Log.Snapshot(ctx, query) })
}

// heldLimit is how many snapshots stay pageable: one per reader that may be in
// the middle of one.
const heldLimit = 4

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
func (s *Service) hold(read audit.Held) {
	s.held = slices.DeleteFunc(s.held, func(each audit.Held) bool { return each.Revision == read.Revision })
	s.held = append(s.held, read)
	if len(s.held) > heldLimit {
		s.held = s.held[1:]
	}
}

// newest is the read answered last, the only one a delta builds on.
func (s *Service) newest() audit.Held {
	if len(s.held) == 0 {
		return audit.Held{}
	}
	return s.held[len(s.held)-1]
}

// take is the log as it is now, kept for its further pages. While the log is in
// the state of a held read, that read is it: no file is read and no entry is
// made again. A revision names one read of this backend, so that no other
// backend's reader is answered with a delta.
func (s *Service) take(writer string) audit.Held {
	labels, now := s.current(), s.Clock.Now().UnixMilli()
	// The state is told before the read and again after it: a read stands for a
	// state only where nothing changed while it was made.
	mark := s.mark(writer, labels)
	for _, each := range s.held {
		if mark != "" && each.Mark == mark && each.From <= now && now < each.Until {
			s.hold(each)
			return each
		}
	}
	read, last := s.read(labels, writer), s.newest()
	if read.Counters.RecentRejections == nil {
		read.Counters.RecentRejections = []audit.Rejection{}
	}
	out := audit.Held{Rows: read.Entries, Entries: audit.Written(read.Entries, last), Counters: audit.Marshal(read.Counters),
		Corrupt: read.Corrupt, Incomplete: read.Incomplete, Names: audit.Names(labels)}
	if mark != "" && now < read.Until && s.mark(writer, labels) == mark {
		out.Mark, out.From, out.Until = mark, now, read.Until
	}
	if last.Revision != "" && audit.Alike(last, out) {
		out.Revision, out.Since, out.Delta = last.Revision, last.Since, last.Delta
	} else {
		s.reads++
		out.Revision = s.Generation + "." + strconv.Itoa(s.reads)
	}
	s.hold(out)
	return out
}
