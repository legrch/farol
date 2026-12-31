package turn

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

var _ capability.HandoffTurns = (*Capability)(nil)

// Build composes over the client a lifetime opened. Over an effect client the
// turn owns the route's admission; over the observing client it replays.
func (c *Capability) Build(route repo.SelectedJournal, over client.ProfileClient, authority peer.Authority, effects bool) (capability.HandoffTurn, error) {
	if route == nil || over == nil || authority == nil {
		return nil, task.ErrUnavailable
	}
	built := &turn{route: route, provider: c.budget.Provider(over), client: over, authority: authority,
		budget: c.budget, fingerprint: c.fingerprint, progress: c.progress, effects: effects}
	if effects {
		selected := route.Selection()
		binding := task.AdmissionBinding{OwnerID: selected.OwnerID, SessionID: selected.SessionID, TaskID: selected.TaskID,
			TaskEpoch: selected.TaskEpoch, ParticipantID: selected.ParticipantID, TurnID: selected.TurnID}
		if !binding.Valid() {
			return nil, task.ErrInvalid
		}
		built.selected = binding
	}
	return built, nil
}
