package audit

import "github.com/legrch/farol/apps/engine/modules/computer/domain/audit"

// What became of one entry of an append.
const (
	Kept    = "kept"
	refused = "refused"
	unknown = "unknown"
)

// Item is one event a writer recorded and the workspace identifier its caller
// used, nil where the operation named none.
type Item struct {
	Event     []byte
	Workspace *string
}

// publish stores the log's own counters where they are owed, and reports that
// none are. Every later turn of the log's work asks again, so that a loss the
// disk would not take for a moment is still there after a restart.
func (s *Service) publish() bool {
	if s.unsaved && s.Repository.SaveCounters(s.Repository.Writer(), s.own) == nil {
		s.unsaved = false
	}
	return !s.unsaved
}

// Workspace is one approved workspace as its owner named it.
type Workspace struct{ ID, Label string }

// appendOwn writes one entry of the log's own, never again when unconfirmed,
// and keeps the log within its limits as any append does: nothing may follow it.
func (s *Service) appendOwn(entry audit.Entry) bool {
	if s.add([]audit.Entry{entry}) != nil {
		s.failed(1)
		return false
	}
	s.prune()
	s.publish()
	return true
}

// failed counts a failure of the log's own work and publishes the count.
func (s *Service) failed(dropped int64) {
	s.count(audit.Counters{WriteFailures: 1, DroppedEntries: dropped})
}

// add writes entries. A write that failed may have written a part.
func (s *Service) add(entries []audit.Entry) error {
	s.known = false
	s.forget()
	return s.Repository.Append(entries)
}

func (s *Service) prune() {
	s.pruned, s.known = s.Clock.Now(), false
	s.forget()
	if s.Repository.Prune() != nil {
		s.failed(0)
	}
}

// keep stores a writer's counters as its diagnostics file. It reports false for
// a file that could not be written; counters it cannot read are not kept.
func (s *Service) keep(writer string, counters []byte) bool {
	if len(counters) == 0 {
		return true
	}
	s.forget()
	value, ok := audit.ParseCounters(counters)
	return ok && audit.Writer(writer) && s.Repository.SaveCounters(writer, value) == nil
}
