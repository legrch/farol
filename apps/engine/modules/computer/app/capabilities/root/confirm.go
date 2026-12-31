package root

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Confirm confirms that a request's execution still names slot.
func (c *Capability[M]) Confirm(slot *session.Slot[*Parts[M]]) func(context.Context, wire.Execution) error {
	return session.Confirmation[*Parts[M]]{Sessions: c.d.Sessions(), Slot: slot}.Confirm
}
