package stop

import (
	"context"

	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// ForgetReleasedStop drops the Stop a fresh start released, once the owner has
// connected over what it left.
func (o *Capability) ForgetReleasedStop(ctx context.Context) error {
	if o == nil || o.store == nil || ctx == nil || ctx.Err() != nil {
		return journal.ErrStopRefused
	}
	return o.store.ForgetReleasedStop(ctx)
}
