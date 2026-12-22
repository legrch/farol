package lease

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/task/app/ports/client"
)

// Admission is the lease in the role of the running app's work admission, as
// the application's port.
type Admission struct{ lease *Lease }

var _ client.Lease = Admission{}

// NewAdmission takes the state directory and the build that holds the lease.
func NewAdmission(directory, generation string) (Admission, error) {
	l, err := New(directory, generation, "admission")
	return Admission{l}, err
}

func (a Admission) Acquire(ctx context.Context) (client.Hold, bool, error) {
	held, busy, err := a.lease.Acquire(ctx)
	if held == nil {
		return nil, busy, published(err)
	}
	return admitted{held}, false, nil
}

type admitted struct{ held *Held }

func (a admitted) Verify() error { return published(a.held.Verify()) }

func (a admitted) Release() error { return published(a.held.Release()) }

// published adds the port's value to a failure; a cancellation stays itself.
func published(err error) error {
	switch {
	case errors.Is(err, ErrLost):
		return errors.Join(client.ErrLeaseLost, err)
	case errors.Is(err, ErrUnsafe):
		return errors.Join(client.ErrLeaseUnsafe, err)
	case errors.Is(err, ErrUnavailable):
		return errors.Join(client.ErrLeaseUnavailable, err)
	}
	return err
}
