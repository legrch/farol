package effect

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// stored finds the route of a change of a stored task, over the binding that the
// journal has of it. A task that the party may not be told of is absent, as for
// its reads, and no Codex is looked for. A stop starts no server.
func (c *Capability) stored(by capabilityport.HandoffParty, effect capabilityport.HandoffEffect) way {
	return func(ctx context.Context) (capabilityport.HandoffGrants, task.Binding, error) {
		var none task.Binding
		if !task.ID(effect.TaskID) {
			return nil, none, domain.ErrInvalid
		}
		window := c.d.Budget.Execution(ctx)
		execution, cancel := window.Context, window.Cancel
		defer cancel()
		// A read of the journal that is cut short fences it, so it takes the call's.
		found, err := c.d.Journal.FindTask(ctx, effect.TaskID)
		if err != nil {
			return nil, none, domain.ErrUnknown
		}
		if found == nil || !by.Client.Owns(found.Task.Admission().Binding) || found.Task.Binding().Provider != task.Codex || !task.Owned(c.d.Origin.OwnerID, found.Task.Parent(), found.Task.Admission().Binding) {
			return nil, none, task.Absent(c.d.Journal.Fenced())
		}
		binding := found.Task.Binding()
		_, err = c.d.Access.Reading(execution, capabilityport.ReadingParams{
			Party:   by,
			Binding: binding,
		})
		if task.RowAlone(err) {
			return nil, none, task.Absent(c.d.Journal.Fenced())
		}
		if err != nil {
			return nil, none, domain.ErrUnavailable
		}
		route, err := c.d.Access.Route(execution, capabilityport.RouteParams{
			Saved:   by.Grants,
			Binding: binding,
			Begin:   effect.Action != task.Cancel,
		})
		return route, binding, err
	}
}

// held is the route of a grant that a change went over.
type held struct {
	grant *capabilityport.HandoffGrant
}

func (h held) Current(context.Context) (*capabilityport.HandoffGrant, error) {
	return h.grant, nil
}
