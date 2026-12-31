package drain

import "context"

// Handoff ends the handoff alone, as the acknowledgement of a retirement needs:
// an unknown end forbids it.
func (c *Capability) Handoff() error {
	return c.deps.Handoff.Retire.run(context.Background())
}
