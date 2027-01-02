package claude

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Refresh publishes the choices of the adopted document, nil where none is
// adopted. The caller holds the writer's turn.
func (c *Capability) Refresh(ctx context.Context, held *document.Object) {
	// Turning off a paused grant changes the saved choice even when
	// both projections are empty. The follower needs the new generation.
	var generation uint64
	if held != nil {
		generation = settings.Claude(held).Generation
	}
	next := c.choices(held)
	changed := c.replace(ctx, next)
	if changed || generation != c.generation {
		c.generation = generation
		c.signal()
	}
}
