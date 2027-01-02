package effect

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Follow sends a message to the running turn, or continues an ended one.
func (c *Capability) Follow(ctx context.Context, input capabilityport.FollowParams) (task.Receipt, error) {
	by, effect := input.Party, input.Effect

	receipt, _, err := c.change(ctx, by, effect, nil, c.follow)
	return receipt, err
}

// follow admits a message or a continue. A continue takes the folder again, under
// the next epoch of the task's admission.
func (c *Capability) follow(ctx context.Context, client task.Client, grant *capabilityport.HandoffGrant, effect *capabilityport.HandoffEffect) (none capabilityport.HandoffScope, err error) {
	found, err := c.d.Observation.Find(ctx, capabilityport.FindParams{
		Grant:  grant,
		TaskID: effect.TaskID,
	})
	if err != nil {
		return none, err
	}
	refreshed, err := c.d.Observation.Refresh(ctx, capabilityport.RefreshParams{
		Grant:  grant,
		Before: found,
	})
	if err != nil {
		return none, domain.ErrUnavailable // Nothing of this change is stored.
	}
	found = refreshed.Snapshot
	if err := c.allowed(ctx, grant, found, effect); err != nil {
		return none, err
	}
	turn := capabilityport.HandoffScope{
		Grant: grant,
		Turn:  found.Task.Admission().Binding.Current(),
	}
	if effect.Action == task.Continue {
		if err := c.idle(ctx, client, grant); err != nil {
			return none, err
		}
		turn.Turn.TaskEpoch++
		if turn.Turn.TurnID, err = c.d.IDs.New(); err != nil {
			return none, domain.ErrUnavailable
		}
	}
	return turn, nil
}
