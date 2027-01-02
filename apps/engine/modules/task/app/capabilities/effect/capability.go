// Package effect is the one way a change of a task is admitted, stored and sent
// once, whoever asks: the participant of a connector or the owner.
package effect

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Deps are the ports of one profile lifetime. Origin is that lifetime's.
type Deps struct {
	Origin   codex.ProfileOrigin
	Journal  capabilityport.ProfileJournal
	Lifetime capabilityport.Profile
	// Access says what a party may be told and change now.
	Access capabilityport.HandoffAccess
	// Observation looks at a stored task.
	Observation capabilityport.HandoffObservation
	// Projects finds the project of a create.
	Projects  capabilityport.AgentProjects
	Revisions clientport.Revisions
	IDs       clientport.IDs
	Clock     clock.Clock
	Budget    capabilityport.Budget
	// Launches is notified after every launch that had a grant.
	Launches capabilityport.LaunchObserver
}

type Capability struct {
	d Deps
}

func New(d Deps) (*Capability, error) {
	if d.Origin == (codex.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Access == nil || d.Observation == nil || d.Projects == nil || d.Revisions == nil || d.IDs == nil || d.Clock == nil || d.Budget == nil || d.Launches == nil {
		return nil, domain.ErrUnavailable
	}
	return &Capability{d: d}, nil
}

// allowed refuses what the status of the task does not offer.
func (c *Capability) allowed(ctx context.Context, grant *capabilityport.HandoffGrant, found *repoport.Snapshot, effect *capabilityport.HandoffEffect) error {
	if found.Task.DispatchID() != "" && found.Task.DispatchID() != effect.DispatchID {
		return domain.ErrDispatch
	}
	if !grant.Capabilities.Granted(grant.Control).Supports(effect.Action) {
		return domain.ErrUnsupported
	}
	if !c.Offered(ctx, capabilityport.OfferedParams{
		Grant: grant,
		Found: found,
	}).Supports(effect.Action) {
		return domain.ErrState
	}
	return nil
}

// visible is the one rule of what a grant shows: a task of this owner, started
// by no Chat turn, under the granted project, folder, model and policy.
func (c *Capability) visible(grant *capabilityport.HandoffGrant, binding task.Binding, parent task.Parent, admission task.AdmissionBinding) bool {
	return task.Owned(c.d.Origin.OwnerID, parent, admission) && grant.Selection.Binding().Same(binding)
}
