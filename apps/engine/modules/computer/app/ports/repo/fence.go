package repo

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// FenceLock is a held exclusion of the execution fence. Releasing it twice
// does nothing.
type FenceLock interface {
	Release() error
}

type BoundWaitResult struct {
	Context context.Context
	Cancel  context.CancelFunc
}

type LockAdmissionResult struct {
	Lock FenceLock
	Busy bool
}

type ListEntriesResult struct {
	Names   []string
	Present bool
}

type InspectEntryResult struct {
	Record fence.Record
	Entry  fence.Entry
}

// Fence is the files of the execution fence under one launch root. Entry names
// are those of the fence directory. A change that may have reached the disk
// fails with an unknown outcome.
type Fence interface {
	// LockMutation excludes a second raise in any process, waiting up to wait.
	LockMutation(ctx context.Context, wait time.Duration) (FenceLock, error)
	// BoundWait bounds another wait by the clock: the context it gives ends after
	// limit, or with ctx.
	BoundWait(ctx context.Context, limit time.Duration) *BoundWaitResult
	// HasMutationLock says whether the directory LockMutation makes stands.
	HasMutationLock() (bool, error)
	// ReclaimMutationLock removes that directory when it is empty, for a caller that knows
	// its holder is gone. Anything else under the name stays.
	ReclaimMutationLock() error
	// LockAdmission takes the lock every Computer effect shares and a raise owns
	// alone. Busy is true with no lock and no error while another holds it.
	LockAdmission(ctx context.Context, exclusive bool) (*LockAdmissionResult, error)
	// ListEntries lists the directory in byte order; Present is false while there
	// is no directory.
	ListEntries() (*ListEntriesResult, error)
	// InspectEntry judges a record file as admission does: without following links.
	InspectEntry(name string) *InspectEntryResult
	// LoadRecord reads a record file wherever its name leads. It returns nil if the
	// record cannot be read or decoded.
	LoadRecord(name string) *fence.Record
	WriteRecord(record fence.Record) error
	// RemoveEntry unlinks an entry; removed is false when it was already gone.
	RemoveEntry(name string) (removed bool, err error)
	// CheckEntry refuses an entry others can reach or that is not one plain file.
	CheckEntry(name string) error
	HasEntry(name string) (bool, error)
	RenameEntry(RenameEntryParams) error
	SyncEntries() error
}

type RenameEntryParams struct {
	From string
	To   string
}
