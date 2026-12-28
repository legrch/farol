package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// CurrentTaskAdmission is injected by trusted composition for this route's
// current admitted execution correlation, for Task/Chat consumers as well.
// WithCurrent calls inspect exactly once
// with an independent value, serialized against admission/revoke/binding
// changes. nil means no current admission; errors mean unavailable, not absent.
// Selected lock order is AccessRepository.WithSnapshot -> this callback.
// WithCurrent itself, including entry before inspect, must perform no native IO.
// Only MutationRequest.WithPublication may perform one workspace-parent mkdir
// or final file publication/verification/guarded undo inside inspect, and only
// trusted root approval renewal may publish one prepared Store snapshot there.
// Other IO stays outside.
// Neither callback may reenter or mutate these owners. Execution withdrawal
// invalidates admission under its own gate, releases it, then makes any separate
// Computer update. It must not expose stale positive admission while persistence
// or coordinated revocation is unsettled; those outcomes belong to its owner.
// No execution-owner-held path may acquire Computer access Store. The owning adapter
// must bind the route to the trusted admission before calling Computer; it cannot
// manufacture proof from a request body or an ambient "latest task" lookup.
type CurrentTaskAdmission interface {
	WithCurrent(context.Context, func(*authority.Binding) error) error
}
