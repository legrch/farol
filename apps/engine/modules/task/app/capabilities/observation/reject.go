package observation

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Reject closes a create that never asked for a turn. No turn can be requested before its thread is durable. Claim the original
// operation before checking the journal again, without opening a provider.
func (c *Capability) Reject(ctx context.Context, before repoport.Snapshot) error {
	if before.Task.Admission().Binding.OwnerID != c.d.Origin.OwnerID {
		return domain.ErrNotFound
	}
	done, err := c.d.Lifetime.Claim(capabilityport.ClaimParams{
		OperationID: before.Pending,
		Caller:      owner,
	})
	if err != nil {
		return err
	}
	defer done()
	// A caller that has left begins no write, and a write that began is finished:
	// cut short, it would leave the journal unsure of it.
	if ctx.Err() != nil {
		return domain.ErrUnavailable
	}
	return c.d.Journal.RejectUnstarted(context.WithoutCancel(ctx), before)
}

// owner claims the operation for the lifetime itself: there is no caller to ask.
func owner(context.Context) error {
	return nil
}
