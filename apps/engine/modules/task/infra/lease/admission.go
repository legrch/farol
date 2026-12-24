// Package lease publishes the product's promotion lease, pkg/lease, as the
// application's port.
package lease

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/pkg/lease"
)

// Admission is the lease in the role of the running app's work admission, as
// the application's port.
type Admission struct{ lease *lease.Lease }

var _ client.Lease = Admission{}

// NewAdmission takes the state directory and the build that holds the lease.
func NewAdmission(directory, generation string) (Admission, error) {
	l, err := lease.New(directory, generation, "admission")
	return Admission{l}, err
}

func (a Admission) Acquire(ctx context.Context) (client.Hold, bool, error) {
	held, busy, err := a.lease.Acquire(ctx)
	if held == nil {
		return nil, busy, published(err)
	}
	return admitted{held}, false, nil
}

type admitted struct{ held *lease.Held }

func (a admitted) Verify() error { return published(a.held.Verify()) }

func (a admitted) Release() error { return published(a.held.Release()) }

// published adds the port's value to a failure; a cancellation stays itself.
func published(err error) error {
	switch {
	case errors.Is(err, lease.ErrLost):
		return errors.Join(client.ErrLeaseLost, err)
	case errors.Is(err, lease.ErrUnsafe):
		return errors.Join(client.ErrLeaseUnsafe, err)
	case errors.Is(err, lease.ErrUnavailable):
		return errors.Join(client.ErrLeaseUnavailable, err)
	}
	return err
}
