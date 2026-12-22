package repo

import (
	"context"
)

// CheckStore reads the access Store's current approval for a connection
// check: its computer generation and whether an approval is present.
type CheckStore interface {
	ApprovalGeneration(context.Context) (generation uint64, present bool, err error)
}
