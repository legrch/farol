package turn

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

var _ capabilityport.HandoffTurns = (*Capability)(nil)

// Build composes over the client a lifetime opened. Over an effect client the
// turn owns the route's admission; over the observing client it replays.
func (c *Capability) Build(route capabilityport.SelectedJournal, over clientport.ProfileClient, authority peerport.Authority, effects bool) (capabilityport.HandoffTurn, error) {
	if route == nil || over == nil || authority == nil {
		return nil, domain.ErrUnavailable
	}
	built := &turn{
		route:     route,
		provider:  c.budget.Provider(over),
		client:    over,
		authority: authority,
		budget:    c.budget,
		progress:  c.progress,
		effects:   effects,
	}
	if effects {
		selected := route.Selection()
		binding := task.AdmissionBinding(selected)
		if !binding.Valid() {
			return nil, domain.ErrInvalid
		}
		built.selected = binding
	}
	return built, nil
}
