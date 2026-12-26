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
	// Whole is nil when the image is still there and all of it is on the disk of
	// the folder of updates.
	Whole(context.Context, sweep.Image) error
	// Retire records that the image may be removed and gives it its retired name.
	Retire(sweep.Image) (sweep.Image, error)
	// Restore gives a retired image its name back.
	Restore(sweep.Image) error
	// Remove removes a retired image, and then its record.
	Remove(context.Context, sweep.Image) error
}
