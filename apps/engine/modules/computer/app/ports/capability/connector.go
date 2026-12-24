package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// ConnectorExecutionCeiling is an independent copy of the original verified
// publication seal. Exporting it does not grant liveness. Trusted root maps it to
// execution's constructor DTO once and retains that issuer with this exact owner.
// Subsequent operations and final disclosure still pass peer.CurrentTaskAdmission.
type ConnectorExecutionCeiling struct {
	Participant authority.Participant
	Approval    authority.Approval
}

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
	WithConnectorCurrent(context.Context, repo.ConnectorHost, func(bool) error) error
}
