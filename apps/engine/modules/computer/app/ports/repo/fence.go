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

type WithinResult struct {
	Context context.Context
	Cancel  context.CancelFunc
}

type AdmissionResult struct {
	Lock FenceLock
	Busy bool
}

type EntriesResult struct {
	Names   []string
	Present bool
}

type InspectResult struct {
	Record fence.Record
	Entry  fence.Entry
}

// Fence is the files of the execution fence under one launch root. Entry names
// are those of the fence directory. A change that may have reached the disk
// fails with an unknown outcome.
type Fence interface {
	// Mutation excludes a second raise in any process, waiting up to wait.
	Mutation(ctx context.Context, wait time.Duration) (FenceLock, error)
	// Within bounds another wait by the clock: the context it gives ends after
	// limit, or with ctx.
	Within(ctx context.Context, limit time.Duration) *WithinResult
	// Held says whether the directory Mutation makes stands.
	Held() (bool, error)
	// Reclaim removes that directory when it is empty, for a caller that knows
	// its holder is gone. Anything else under the name stays.
	Reclaim() error
	// Admission takes the lock every Computer effect shares and a raise owns
	// alone. Busy is true with no lock and no error while another holds it.
	Admission(ctx context.Context, exclusive bool) (*AdmissionResult, error)
	// Entries lists the directory in byte order; Present is false while there
	// is no directory.
	Entries() (*EntriesResult, error)
	// Inspect judges a record file as admission does: without following links.
	Inspect(name string) *InspectResult
	// Load reads a record file wherever its name leads. It returns nil if the
	// record cannot be read or decoded.
	Load(name string) *fence.Record
	Write(record fence.Record) error
	// Remove unlinks an entry; removed is false when it was already gone.
	Remove(name string) (removed bool, err error)
	// Private refuses an entry others can reach or that is not one plain file.
	Private(name string) error
	Exists(name string) (bool, error)
	Rename(RenameParams) error
	Sync() error
}

type RenameParams struct {
	From string
	To   string
}
