package repo

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// Why the stored live tasks were not loaded or saved. A caller decides with
// errors.Is; the texts are for a person.
var (
	ErrRegistryUnsafe      = errors.New("stored live tasks are not private")
	ErrRegistryCorrupt     = errors.New("stored live tasks are corrupt")
	ErrRegistryUnreadable  = errors.New("stored live tasks cannot be read")
	ErrRegistryUnavailable = errors.New("stored live tasks are unavailable on this system")
	// A save that fails matches exactly one of these two. ErrRegistryUnsaved
	// says that the old state is certainly still stored; everything else must
	// be taken as ErrRegistryUnknown.
	ErrRegistryUnsaved = errors.New("live tasks were not saved")
	ErrRegistryUnknown = errors.New("live tasks may have been saved")
)

// Hold is what a save needs of an exclusion its caller holds: proof, directly
// before the new state takes effect, that the caller is still the one holder.
type Hold interface {
	Verify() error
}

// Registry is where the live tasks are stored. One owner at a time has it.
type Registry interface {
	// Own takes that ownership, creating the place if it is absent. It waits only
	// briefly for another owner: busy says that there is one.
	Own(ctx context.Context) (owned Owned, busy bool, err error)
}

// Owned is the stored live tasks in the hands of their one owner.
type Owned interface {
	// Load reports found false, and no error, when nothing was ever stored.
	Load(ctx context.Context) (state registry.Stored, found bool, err error)
	// Save replaces the stored state, dated at. A nil hold is no hold. A save
	// that was not made for a lost hold also matches the hold's own error.
	Save(ctx context.Context, state registry.Stored, at time.Time, hold Hold) error
	// Confirm settles what is stored after a save of unknown outcome. nil: next
	// is stored and durable. ErrRegistryUnsaved: previous is still stored, or
	// nothing when previous is nil. ErrRegistryUnknown: neither is proven, and a
	// state that can be read but not made durable is that too.
	Confirm(ctx context.Context, next registry.Stored, previous *registry.Stored) error
	// Sweep removes earlier Agent inputs outside a confirmed inventory.
	Sweep(ctx context.Context, state registry.Stored) error
	// Close gives the ownership up, once a running save has ended. It does nothing
	// a second time.
	Close() error
}
