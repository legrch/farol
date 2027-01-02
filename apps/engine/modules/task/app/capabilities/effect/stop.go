package effect

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Stop asks Codex once to interrupt the named turn, then looks whether it ended.
// The receipt is that of the stop.
func (c *Capability) Stop(ctx context.Context, input capabilityport.StopParams) (none capabilityport.HandoffStopped, err error) {
	by, effect := input.Party, input.Effect

	_, went, err := c.change(ctx, by, effect, nil, c.stop)
	if err != nil {
		return none, err
	}
	// The owner's way is read anew. A party without one looks under the grant that
	// the change went over.
	if !by.OwnWay {
		by.Grants = held{went}
	}
	// From here on a withheld answer must not read as a refusal.
	grant, err := c.d.Access.Enter(ctx, by)
	if err != nil {
		return none, domain.ErrUnknown
	}
	if _, _, err := c.latest(ctx, grant, effect.TaskID); err != nil {
		return none, domain.ErrUnknown
	}
	// The look may have settled the stop too.
	stop, err := c.d.Observation.Operation(ctx, capabilityport.OperationParams{
		Grant:       grant,
		OperationID: effect.OperationID,
	})
	if err != nil {
		return none, domain.ErrUnknown
	}
	stopped, err := c.d.Observation.Operation(ctx, capabilityport.OperationParams{
		Grant:       grant,
		OperationID: effect.DispatchID,
	})
	if err != nil || c.d.Access.Disclose(ctx, capabilityport.DiscloseParams{
		Party: by,
		Grant: grant,
	}) != nil {
		return none, domain.ErrUnknown
	}
	return capabilityport.HandoffStopped{
		Ended:   stopped.Receipt.Lifecycle.Terminal(),
		Receipt: stop.Receipt,
	}, nil
}

// stop admits a stop of a turn that is known and runs. A message or an earlier
// stop whose outcome is unknown does not hold it back once the turn is seen to
// run: once this stop is stored that one is never known, and never sent again. A
// stop that is refused before leaves it to be learned. Without an unknown one no
// observation is needed, for Codex itself looks at the turn.
func (c *Capability) stop(ctx context.Context, _ task.Client, grant *capabilityport.HandoffGrant, effect *capabilityport.HandoffEffect) (none capabilityport.HandoffScope, err error) {
	found, err := c.d.Observation.Find(ctx, capabilityport.FindParams{
		Grant:  grant,
		TaskID: effect.TaskID,
	})
	if err != nil {
		return none, err
	}
	observed := false
	if found.Pending != "" {
		refreshed, err := c.d.Observation.Refresh(ctx, capabilityport.RefreshParams{
			Grant:  grant,
			Before: found,
		})
		if err != nil {
			return none, domain.ErrUnavailable // Nothing of this stop is stored.
		}
		found, observed = refreshed.Snapshot, refreshed.Observed
	}
	if err := c.allowed(ctx, grant, found, effect); err != nil {
		return none, err
	}
	if found.Pending != "" && !observed {
		return none, domain.ErrUnavailable
	}
	effect.Expected, effect.Replaces = found.Task.Reference(), found.Pending
	return capabilityport.HandoffScope{
		Grant: grant,
		Turn:  found.Task.Admission().Binding.Current(),
	}, nil
}

// A read-only slot sees the journal. Only a controller holding the turnstile
// may settle a pending operation or refresh a running turn.
func (c *Capability) latest(ctx context.Context, grant *capabilityport.HandoffGrant, taskID string) (*repoport.Snapshot, bool, error) {
	var release func()
	if grant.Control {
		release = c.d.Lifetime.TryHold(ctx)
		if release != nil {
			defer release()
		}
	}
	found, err := c.d.Observation.Find(ctx, capabilityport.FindParams{
		Grant:  grant,
		TaskID: taskID,
	})
	if err != nil {
		return nil, false, err
	}
	if release == nil {
		return found, found.Pending == "" && found.Task.Lifecycle() != task.Running, nil
	}
	refreshed, err := c.d.Observation.Refresh(ctx, capabilityport.RefreshParams{
		Grant:  grant,
		Before: found,
	})
	if err != nil {
		return nil, false, err
	}
	return refreshed.Snapshot, refreshed.Observed, nil
}
