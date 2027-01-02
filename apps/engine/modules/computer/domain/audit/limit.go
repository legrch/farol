package audit

import "time"

// Day is the unit of retention and of segment rotation.
const Day = 24 * time.Hour

// Limits bound what the operations directory keeps.
type Limits struct {
	Days         int
	Bytes        int64
	SegmentBytes int64
	Entries      int
}

// Kept is the limits of the existing files.
var Kept = Limits{
	Days:         30,
	Bytes:        8 * 1024 * 1024,
	SegmentBytes: 64 * 1024,
	Entries:      20000,
}

const (
	// Slack is how far a segment may pass its size before it is not read: the
	// last record that reached the size, and one more of another writer.
	Slack = 16384
	// PageBytes bounds one page of a snapshot.
	PageBytes = 256 * 1024
	// BatchEntries bounds one append.
	BatchEntries = 64
)

// Cutoff is the oldest time, in milliseconds, that is still kept at now.
func (l Limits) Cutoff(now int64) int64 {
	return now - int64(l.Days)*Day.Milliseconds()
}

// Leaves is the first time at which what is dated at is no longer kept.
func (l Limits) Leaves(at int64) int64 {
	return at + int64(l.Days)*Day.Milliseconds() + 1
}
