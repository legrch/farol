package repo

import (
	"context"
)

// Scratch is the qualified private directory the clients of one lifetime work
// in. Device and Inode let the client boundary refuse a directory swapped in
// later.
type Scratch struct {
	Path   string
	Device uint64
	Inode  uint64
}

// ScratchJoins are the two original facts a scratch release requires. Neither is
// inferred from cancellation or from a close request.
type ScratchJoins struct {
	ClientsExited bool
	CallsReturned bool
}

// ScratchDirectory holds the scratch of one lifetime. Open allocates at most
// once; Close releases the original pins once.
type ScratchDirectory interface {
	OpenScratch(context.Context) (Scratch, error)
	CloseScratch(context.Context, ScratchJoins) error
}
