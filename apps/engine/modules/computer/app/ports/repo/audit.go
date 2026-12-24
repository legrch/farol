package repo

import "github.com/legrch/farol/apps/engine/modules/computer/domain/audit"

// AuditRead is the operations directory read once: every readable entry of the
// window in file order, and what other writers could not record.
type AuditRead struct {
	Entries  []audit.Entry
	Counters audit.Counters
	Corrupt  int64
	// Incomplete means a current segment could not be read to its end.
	Incomplete bool
	// Undamaged names, where lines cannot be read, the entries written after
	// the last of them: nothing written later about one of these is in such a
	// line.
	Undamaged map[string]bool
	// Until is the time from which the same files read differently, because
	// something in them ages out. Zero where this read stands for no later one:
	// a file did not open, or an append may be in flight.
	Until int64
}

// Audit is the one writer of the operations directory. A failed write may have
// stored any part of what it was given, so it is never written again.
type Audit interface {
	// Append stores the lines of entries in order and returns once they are on disk.
	Append(entries []audit.Entry) error
	// Prune applies retention and keeps the segment indexes.
	Prune() error
	// Read never prunes. The diagnostics files of the excluded writers, whose
	// counters the caller holds, are not counted.
	Read(labels []audit.Label, exclude ...string) AuditRead
	// Mark tells the files Read would read by what the filesystem says of them,
	// without reading one: after any change to them it is another. It reports
	// false where it cannot tell.
	Mark(exclude ...string) (string, bool)
	Labels() []audit.Label
	SaveLabels(labels []audit.Label) error
	SaveCounters(writer string, counters audit.Counters) error
	// Writer is the name of this writer's own diagnostics.
	Writer() string
	NewID() string
}
