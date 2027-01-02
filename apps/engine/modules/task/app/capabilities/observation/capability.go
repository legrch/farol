// Package observation looks at a stored task: what the journal has of it, what
// Codex says of it now, and what of that is stored.
package observation

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Deps are the ports of one profile lifetime. Origin is that lifetime's.
type Deps struct {
	Origin   codex.ProfileOrigin
	Journal  capabilityport.ProfileJournal
	Lifetime capabilityport.Profile
	Access   capabilityport.HandoffAccess
	// Grants is the saved route, which a Sweep asks before an agent's grant.
	Grants capabilityport.HandoffGrants
	Clock  clock.Clock
}

type Capability struct {
	d Deps
}

func New(d Deps) (*Capability, error) {
	if d.Origin == (codex.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Access == nil || d.Grants == nil || d.Clock == nil {
		return nil, domain.ErrUnavailable
	}
	return &Capability{d: d}, nil
}

// visible is the one rule of what a grant shows: a task of this owner, started
// by no Chat turn, under the granted project, folder, model and policy.
func (c *Capability) visible(grant *capabilityport.HandoffGrant, binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return task.Owned(c.d.Origin.OwnerID, parent, admission) && grant.Selection.Binding().Same(binding)
}

// look reads one turn, under the binding of today: the volume may have been
// renumbered since the turn was started.
func look(ctx context.Context, turn capabilityport.HandoffTurn, binding task.Binding, at task.Reference) (clientport.Observation, error) {
	seen, err := turn.Observe(ctx, clientport.ObserveParams{
		Binding: binding,
		At:      at,
	})
	if err == nil && (seen.Reference != at || seen.Lifecycle != task.Running && !seen.Lifecycle.Terminal()) {
		err = domain.ErrIdentity
	}
	return seen, err
}
