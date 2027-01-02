package delivery

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
)

// Edits is the delivery that the folder commands of a launch ask: d, or, for a
// launch without a mutation owner, one that is never available.
func Edits(d *Capability) capabilityport.FolderEdits {
	if d == nil {
		return unavailable{}
	}
	return d
}

type unavailable struct{}

// Observe says that a request which is already over sent nothing.
func (unavailable) Observe(ctx context.Context, _ delivery.Pending) (*capabilityport.FolderOffer, error) {
	if err := ctx.Err(); err != nil {
		return nil, proven(ctx, err)
	}
	return nil, absent
}

func (unavailable) Acknowledge(context.Context, capabilityport.FolderReceipt) error {
	return absent
}
