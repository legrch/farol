package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// CurrentConnectorGuard is mandatory, root-selected and synchronous; its entry
// performs no IO. It serializes host/settings fences with inspect exactly once.
// Only MutationRequest.WithPublication may perform bounded final native file
// publication/verification/guarded undo inside inspect; other IO stays outside.
// Trusted root approval renewal may perform one final prepared Store snapshot
// rename here; its staging, durability and readback stay outside these gates.
// true requires this exact authenticated host lifetime and unchanged policy
// seal; time-only approval renewal is permitted. No permissive default exists.
// Lock order: AccessSnapshot -> connector owner -> guard. Fence changes release
// the guard before withdrawing the owner; no guard-held path may acquire Store
// or the connector owner. Neither inspect nor the guard may reenter these owners.
// Authentication, physical host qualification and shutdown remain root duties.
type CurrentConnectorGuard interface {
	WithConnectorCurrent(context.Context, connector.Host, func(bool) error) error
}
