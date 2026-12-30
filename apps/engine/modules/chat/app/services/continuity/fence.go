package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// HeldFences are the fences of one launch, none of which comes down by itself
// before the recovery concluded. A fence record is also what makes the next
// launch look into the store: with the last one lowered before every missing one
// was raised, a start that ends in between would leave a summary that may still
// run without its fence for good. The reconciliation raises first and then takes
// down whatever is over, so nothing is lost by the wait.
type HeldFences struct {
	client.ContextFences
	// follow says that they come down again. The recovery's turn guards it, which
	// everything that lowers one holds.
	follow bool
}

// HoldFences holds the fences until a Service over them has concluded.
func HoldFences(fences client.ContextFences) *HeldFences { return &HeldFences{ContextFences: fences} }

func (f *HeldFences) Lower(ctx context.Context, operationID string) error {
	if !f.follow {
		return nil
	}
	return f.ContextFences.Lower(ctx, operationID)
}

func (f *HeldFences) Release(ctx context.Context, taskID string) error {
	if !f.follow {
		return nil
	}
	return f.ContextFences.Release(ctx, taskID)
}
