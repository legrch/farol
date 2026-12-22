package repo

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/modules/task/domain/registry"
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

// Registry is the stored state of the live tasks.
type Registry interface {
	// Load reports found false, and no error, when nothing was ever stored.
	Load(ctx context.Context) (state registry.Stored, found bool, err error)
	// Save replaces the stored state, dated at. A nil hold is no hold. A save
	// that was not made for a lost hold also matches the hold's own error.
	Save(ctx context.Context, state registry.Stored, at time.Time, hold Hold) error
}
