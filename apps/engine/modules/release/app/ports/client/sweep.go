package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
)

// SweepDisk reaches the application images below the folder of updates.
type SweepDisk interface {
	// Open holds the folder of updates at root.
	Open(root string) (SweepRoot, error)
}

// SweepFound is what the folder of updates has.
type SweepFound struct {
	Images []sweep.Image
	// Kept says what is left alone, and why, for the log.
	Kept []string
}

// SweepRoot is one held folder of updates. What it does to an image it does in the
// folder it holds, and only to the very object the image says it is. An error of a
// change leaves the image, or its rest under the retired name with the record that
// lets a later start finish.
type SweepRoot interface {
	Close()
	// Resting is whether certainly no record says that an update, a restore or a
	// download is open.
	Resting() (bool, error)
	// Settle drops the record of each removal that has nothing left, and finds the
	// images, those whose removal has only begun included.
	Settle(context.Context) (*SweepFound, error)
	// Phase is what the journal of the operation says now.
	Phase(sweep.Image) (string, error)
	// Configuration is the text of every saved configuration, with that of Codex.
	Configuration(ctx context.Context, codex string) (string, error)
	// Used is what the processes of this user hold open or name.
	Used(context.Context) ([]string, error)
	// Prove is nil when all of the image is what Farol recorded: its content has the
	// digest and, once it is retired, what is left of it is only what the record of
	// its removal lists.
	Prove(context.Context, sweep.Image) error
	// Retire records what of a proven image may be removed and gives it its retired
	// name.
	Retire(sweep.Image) (sweep.Image, error)
	// Restore gives a retired image its name back.
	Restore(sweep.Image) error
	// Remove removes what its record lists of a retired image, and then the record.
	Remove(context.Context, sweep.Image) error
}
