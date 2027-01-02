package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Reading is the grant to read the stored work of a binding, with the approval,
// the project and the folders asked. It has no control. Its refusal says why.
func (c *Capability) Reading(ctx context.Context, input capabilityport.ReadingParams) (*capabilityport.HandoffGrant, error) {
	by, binding := input.Party, input.Binding

	grant, err := c.d.Agents.Journal(ctx, binding)
	if err != nil {
		return nil, err
	}
	if !c.live(grant) || grant.RecheckJournal == nil {
		return nil, domain.ErrUnavailable
	}
	if _, err := c.Covers(ctx, capabilityport.CoversParams{
		Party: by,
		Grant: grant,
	}); err != nil {
		return nil, err
	}
	if err := grant.RecheckJournal(ctx, binding); err != nil {
		return nil, err
	}
	reader := *grant
	reader.Control = false
	return &reader, nil
}
