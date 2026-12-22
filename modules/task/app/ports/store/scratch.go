package store

import (
	"context"
)

// SelectedScratch is the qualified private directory one selected read is given.
// Device and Inode let the client boundary refuse a directory swapped in later.
type SelectedScratch struct {
	Path          string
	Device, Inode uint64
}

// SelectedJoins are the two original facts a scratch release requires. Neither
// is inferred from cancellation or from a close request.
type SelectedJoins struct{ OriginalClientExit, ReadHandlersDrained bool }

// SelectedDirectory holds the scratch of one selected read. Open allocates at
// most once; Close releases the original pins once.
type SelectedDirectory interface {
	Open(context.Context) (SelectedScratch, error)
	Close(context.Context, SelectedJoins) error
}
