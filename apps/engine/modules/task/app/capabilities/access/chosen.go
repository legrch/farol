package access

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// Chosen is the route over a candidate: the grant of work on it, made when it is
// read.
func (c *Capability) Chosen(candidate publication.Candidate) capabilityport.HandoffGrants {
	return chosen{c.d.Agents, candidate}
}

type chosen struct {
	agents    capabilityport.AgentGrants
	candidate publication.Candidate
}

func (f chosen) Current(ctx context.Context) (*capabilityport.HandoffGrant, error) {
	return f.agents.Execute(ctx, f.candidate)
}
