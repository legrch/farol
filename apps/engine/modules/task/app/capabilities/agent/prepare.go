package agent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Prepared is the shared server as it was observed and the proof of the
// program that it runs.
type Prepared struct {
	Program codex.Probed
	Server  codex.Server
}

// Prepare makes sure that the Codex an agent would work over runs and is proven.
// Callers that ask at once share one preparation, which belongs to the engine: a
// caller that leaves ends only its own waiting. A finished one is not kept.
func (c *Capability) Prepare(ctx context.Context) (Prepared, error) {
	prepared, err := c.prepare(ctx, true)
	if err != nil {
		return Prepared{}, err
	}
	return *prepared, nil
}
