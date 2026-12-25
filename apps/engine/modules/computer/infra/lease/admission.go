package lease

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	promotion "github.com/legrch/farol/pkg/lease"
)

// Admission is the product's promotion lease in the role of the running app's
// work admission: a guarded edit and an installed update exclude each other on
// that one file.
type Admission struct{ lease *promotion.Lease }

var _ peer.DocumentLeases = Admission{}

// NewAdmission takes the state directory and the build that holds the lease.
func NewAdmission(directory, generation string) (Admission, error) {
	l, err := promotion.New(directory, generation, "admission")
	return Admission{l}, err
}

// Acquire takes the lease without waiting. A busy, unsafe or unusable lease
// refuses the admission, as it always has: the edit does not start.
func (a Admission) Acquire(ctx context.Context) (peer.DocumentLease, error) {
	held, _, err := a.lease.Acquire(ctx)
	if held == nil || err != nil {
		return nil, nil
	}
	return admitted{held}, nil
}

type admitted struct{ held *promotion.Held }

func (a admitted) Verify(context.Context) bool { return a.held.Verify() == nil }

// Release ends the hold. The kernel releases it with the descriptor whatever
// the close answers.
func (a admitted) Release(context.Context) { _ = a.held.Release() }
