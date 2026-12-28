package repo

import "github.com/legrch/farol/apps/engine/modules/computer/domain/audit"

// Audit is the one writer of the operations directory. A failed write may have
// stored any part of what it was given, so it is never written again.
type Audit interface {
	// Append stores the lines of entries in order and returns once they are on disk.
	Append(entries []audit.Entry) error
	// Prune applies retention and keeps the segment indexes.
	Prune() error
	// Read never prunes. The diagnostics files of the excluded writers, whose
	// counters the caller holds, are not counted.
	Read(labels []audit.Label, exclude ...string) audit.Read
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
