package capability

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// HandoffAccess is what a party may be told and change: the live grant of a
// route, the grant to read the stored work of a binding, and the one to look at it
// over Codex.
type HandoffAccess interface {
	// Current reads the live grant of a route. One that is not whole, of another
	// lifetime, without sight or expired is task.ErrUnavailable.
	Current(ctx context.Context, route HandoffGrants) (*HandoffGrant, error)
	// Enter asks the party's caller, then reads the live grant of its route and
	// checks its folder. Its Control is what both of them give.
	Enter(ctx context.Context, by HandoffParty) (*HandoffGrant, error)
	// Covers asks the party whether it may read the folder of the grant, and says
	// whether it may also execute in it.
	Covers(ctx context.Context, by HandoffParty, grant *HandoffGrant) (control bool, err error)
	// Offers asks the party whether it may work in the folder of a listed
	// project, as Covers does for a grant.
	Offers(ctx context.Context, by HandoffParty, candidate publication.Candidate) (bool, error)
	// Disclose rechecks the publication, the folder and the caller after a read.
	Disclose(ctx context.Context, by HandoffParty, grant *HandoffGrant) error
	// Reading is the grant to read the stored work of a binding. It has no control,
	// and its refusal says why.
	Reading(ctx context.Context, by HandoffParty, binding task.Binding) (*HandoffGrant, error)
	// Reread asks a reading grant again after the read, and says why it refuses.
	Reread(ctx context.Context, by HandoffParty, reader *HandoffGrant) error
	// Observing is the grant over which Codex may be asked about a row of the
	// binding: the route while it covers it, and else an agent's. begin lets a
	// Codex be started for it.
	Observing(ctx context.Context, route HandoffGrants, binding task.Binding, begin bool) (*HandoffGrant, error)
}
