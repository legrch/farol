package root

import (
	"context"

	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Confirm confirms that a request's execution still names slot.
func (c *Capability[M]) Confirm(slot *sessioncap.Slot[*Parts[M]]) func(context.Context, identity.Execution) error {
	return sessioncap.Confirmation[*Parts[M]]{
		Sessions: c.d.Sessions.Sessions(),
		Slot:     slot,
	}.Confirm
}
