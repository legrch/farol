package repo

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Audit is the one writer of the operations directory. A failed write may have
// stored any part of what it was given, so it is never written again.
type Audit interface {
	// AppendEntries stores the lines of entries in order and returns once they are on disk.
	AppendEntries(entries []audit.Entry) error
	// PruneSegments applies retention and keeps the segment indexes.
	PruneSegments() error
	// ReadEntries never prunes. The diagnostics files of the excluded writers, whose
	// counters the caller holds, are not counted.
	ReadEntries(ReadEntriesParams) audit.Read
	// FindMark tells the files Read would read by what the filesystem says of them,
	// without reading one: after any change to them it is another. It reports
	// nil where it cannot tell.
	FindMark(exclude []string) *string
	ListLabels() []audit.Label
	SaveLabels(labels []audit.Label) error
	SaveCounters(SaveCountersParams) error
	// WriterName is the name of this writer's own diagnostics.
	WriterName() string
	NewID() string
}

type ReadEntriesParams struct {
	Labels  []audit.Label
	Exclude []string
}

type SaveCountersParams struct {
	Writer   string
	Counters audit.Counters
}

type InterruptedWrites interface {
	UnsettledWrites() map[string]time.Time
}
