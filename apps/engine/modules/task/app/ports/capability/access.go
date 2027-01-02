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
	// lifetime, without sight or expired is domain.ErrUnavailable.
	Current(ctx context.Context, route HandoffGrants) (*HandoffGrant, error)
	// Enter asks the party's caller, then reads the live grant of its route and
	// checks its folder. Its Control is what both of them give.
	Enter(ctx context.Context, by HandoffParty) (*HandoffGrant, error)
	// Covers asks the party whether it may read the folder of the grant, and says
	// whether it may also execute in it. A grant with control is asked as the
	// agents' sandbox, which writes, whatever its own is: it may reach a turn that
	// writes. A grant without control keeps its own.
	Covers(context.Context, CoversParams) (control bool, err error)
	// Offers asks the party whether it may work in the folder of a listed
	// project, as Covers does for a grant.
	Offers(context.Context, OffersParams) (bool, error)
	// Disclose rechecks the publication, the folder and the caller after a read.
	Disclose(context.Context, DiscloseParams) error
	// Reading is the grant to read the stored work of a binding. It has no control,
	// and its refusal says why.
	Reading(context.Context, ReadingParams) (*HandoffGrant, error)
	// Reread asks a reading grant again after the read, and says why it refuses.
	Reread(context.Context, RereadParams) error
	// Route is the way to the work on the stored binding of a task: the saved
	// route while it covers the binding, and else an agent's, whose Codex is found
	// now and whose work each read grants anew. begin lets a Codex be started.
	Route(context.Context, RouteParams) (HandoffGrants, error)
	// Chosen is the way to the work on a candidate that was found.
	Chosen(candidate publication.Candidate) HandoffGrants
	// Observing is the grant over which Codex may be asked about a row of the
	// binding: the route while it covers it, and else an agent's. begin lets a
	// Codex be started for it.
	Observing(context.Context, ObservingParams) (*HandoffGrant, error)
}

type CoversParams struct {
	Party HandoffParty
	Grant *HandoffGrant
}

type OffersParams struct {
	Party     HandoffParty
	Candidate publication.Candidate
}

type DiscloseParams struct {
	Party HandoffParty
	Grant *HandoffGrant
}

type ReadingParams struct {
	Party   HandoffParty
	Binding task.Binding
}

type RereadParams struct {
	Party  HandoffParty
	Reader *HandoffGrant
}

type RouteParams struct {
	Saved   HandoffGrants
	Binding task.Binding
	Begin   bool
}

type ObservingParams struct {
	Route   HandoffGrants
	Binding task.Binding
	Begin   bool
}
