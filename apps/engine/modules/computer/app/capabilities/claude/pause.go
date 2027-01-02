package claude

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Pause waits out every reader of the old approval before a document whose
// choices differ is saved or adopted. The caller holds the writer's turn
// through readback and adoption.
func (c *Capability) Pause(ctx context.Context, candidate *document.Object) {
	current := c.deps.Pointer.Load()
	if current == retired || current.same(c.choices(candidate)) {
		return
	}
	if c.replace(ctx, nil) {
		c.signal()
	}
}
