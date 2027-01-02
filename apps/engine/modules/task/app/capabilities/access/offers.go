package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// Offers asks the party whether it may work in the folder of the candidate.
func (c *Capability) Offers(ctx context.Context, input capabilityport.OffersParams) (bool, error) {
	by, candidate := input.Party, input.Candidate

	return c.asks(ctx, by, publication.AgentProject{
		OwnerID:    c.d.Origin.OwnerID,
		Generation: candidate.ComputerGeneration,
		Sandbox:    publication.AgentSandbox,
	},
		candidate.Binding)
}
