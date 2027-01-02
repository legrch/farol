package observation

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Sweep closes creates without a thread from the journal alone, then looks at one
// unfinished task over its observing grant, for which no Codex is started. A
// released start can coexist with a new one. Rotate in task ID order so a missing
// turn cannot starve the next task. A terminal event alone cannot
// establish the final text, and a missing turn is never an invitation to send.
func (c *Capability) Sweep(ctx context.Context, input capabilityport.SweepParams) (none capabilityport.HandoffSwept, err error) {
	after, kept := input.After, input.Kept

	busy := capabilityport.HandoffSwept{
		Unfinished: true,
		Last:       after,
		Grant:      kept,
	}
	rows, held, err := c.closeUnstarted(ctx)
	if errors.Is(err, errTurnstile) {
		return busy, nil
	} else if err != nil {
		return none, err
	}
	var ahead, behind []repoport.Snapshot
	for _, row := range rows {
		before := row.Snapshot
		t := before.Task
		switch {
		case row.Unstarted || !c.own(t) || !before.Task.Unsettled(before.Pending):
		case t.ID() > after:
			ahead = append(ahead, before)
		default:
			behind = append(behind, before)
		}
	}
	queue := append(ahead, behind...)
	for _, before := range queue {
		grant, err := c.kept(ctx, kept, before.Task.Binding())
		// A refusal of this row alone leaves the look to the next one.
		if task.RowAlone(err) {
			continue
		}
		if err != nil {
			return none, err
		}
		release := c.d.Lifetime.TryHold(ctx)
		if release == nil {
			busy.Grant = grant
			return busy, nil
		}
		defer release()
		found, err := c.Find(ctx, capabilityport.FindParams{
			Grant:  grant,
			TaskID: before.Task.ID(),
		})
		if err != nil {
			return none, err
		}
		refreshed, err := c.Refresh(ctx, capabilityport.RefreshParams{
			Grant:  grant,
			Before: found,
		})
		if err != nil {
			return none, err
		}
		now := refreshed.Snapshot
		return capabilityport.HandoffSwept{
			Unfinished: held || now.Task.Unsettled(now.Pending) || len(queue) > 1,
			Last:       before.Task.ID(),
			Grant:      grant,
		}, nil
	}
	return capabilityport.HandoffSwept{Unfinished: held}, nil
}

var errTurnstile = errors.New("another call is inside")

// closeUnstarted rejects the creates that never asked for a turn and answers the
// journal's rows. held says that one of those creates is still claimed.
func (c *Capability) closeUnstarted(ctx context.Context) (rows []repoport.ProfileTask, held bool, err error) {
	release := c.d.Lifetime.TryHold(ctx)
	if release == nil {
		return nil, false, errTurnstile
	}
	defer release()
	rows, err = c.d.Journal.List(ctx)
	if err != nil {
		return nil, false, domain.ErrUnknown
	}
	for _, row := range rows {
		if !row.Unstarted || row.Snapshot.Task.Admission().Binding.OwnerID != c.d.Origin.OwnerID {
			continue
		}
		if err := c.Reject(ctx, row.Snapshot); err == capabilityport.ErrHandoffHeld {
			held = true
		} else if err != nil {
			return nil, false, err
		}
	}
	return rows, held, nil
}

// kept is the grant of the last look where it still is one for this binding, and
// otherwise a new one.
func (c *Capability) kept(ctx context.Context, grant *capabilityport.HandoffGrant, binding task.Binding) (*capabilityport.HandoffGrant, error) {
	if grant != nil && grant.Selection.Binding().Same(binding) && c.d.Clock.Now().Before(grant.ExpiresAt) &&
		grant.Authority.Recheck(ctx, grant.Selection.Binding()) == nil {
		return grant, nil
	}
	return c.d.Access.Observing(ctx, capabilityport.ObservingParams{
		Route:   c.d.Grants,
		Binding: binding,
		Begin:   false,
	})
}

// own reports a task of this owner's Codex that no Chat turn started.
func (c *Capability) own(t task.Task) bool {
	return t.Binding().Provider == task.Codex && task.Owned(c.d.Origin.OwnerID, t.Parent(), t.Admission().Binding)
}
