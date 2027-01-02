// Package lease publishes the product's promotion lease, pkg/lease, as Chat's
// port.
package lease

import (
	"context"
	"errors"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/pkg/lease"
)

// Client is the lease in the role of the running app's work admission.
type Client struct {
	lease *lease.Lease
}

var _ clientport.Lease = Client{}

// NewAdmission takes the state directory and the build that holds the lease.
func NewAdmission(directory, generation string) (Client, error) {
	l, err := lease.New(directory, generation, "admission")
	return Client{l}, err
}

func (a Client) Acquire(ctx context.Context) (*clientport.AcquireResult, error) {
	held, busy, err := a.lease.Acquire(ctx)
	if held == nil {
		return &clientport.AcquireResult{
			Hold: nil,
			Busy: busy,
		}, published(err)
	}
	return &clientport.AcquireResult{
		Hold: admitted{held},
		Busy: false,
	}, nil
}

type admitted struct {
	held *lease.Held
}

func (a admitted) Verify() error {
	return published(a.held.Verify())
}

func (a admitted) Release() error {
	return published(a.held.Release())
}

// published adds the port's value to a failure; a cancellation stays itself.
func published(err error) error {
	switch {
	case errors.Is(err, lease.ErrLost):
		return errors.Join(clientport.ErrLeaseLost, err)
	case errors.Is(err, lease.ErrUnsafe):
		return errors.Join(clientport.ErrLeaseUnsafe, err)
	case errors.Is(err, lease.ErrUnavailable):
		return errors.Join(clientport.ErrLeaseUnavailable, err)
	}
	return err
}
