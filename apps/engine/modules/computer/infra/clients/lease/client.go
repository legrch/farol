package lease

import (
	"context"
	"log"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	promotion "github.com/legrch/farol/pkg/lease"
)

// Client excludes concurrent edits across processes through the shared lease.
type Client struct {
	lease *promotion.Lease
}

var _ peerport.DocumentLeases = Client{}

// NewAdmission takes the state directory and the build that holds the lease.
func NewAdmission(directory, generation string) (Client, error) {
	l, err := promotion.New(directory, generation, "admission")
	return Client{l}, err
}

// Acquire takes the lease without waiting. A busy, unsafe or unusable lease
// refuses the admission, as it always has: the edit does not start.
func (a Client) Acquire(ctx context.Context) (peerport.DocumentLease, error) {
	held, _, err := a.lease.Acquire(ctx)
	if held == nil || err != nil {
		return nil, nil
	}
	return admitted{held}, nil
}

type admitted struct {
	held *promotion.Held
}

func (a admitted) Verify(context.Context) bool {
	return a.held.Verify() == nil
}

// Release ends the hold. The kernel releases it with the descriptor whatever
// the close answers.
func (a admitted) Release(context.Context) {
	if err := a.held.Release(); err != nil {
		log.Println("computer settings lease release failed")
	}
}
