package codex

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Lifecycle answers with the client.TurnFinder contract: Observe without a read
// of the turn's items.
func (c *Client) Lifecycle(parent context.Context, input clientport.LifecycleParams) (task.Lifecycle, error) {
	b, ref := input.Binding, input.Turn

	seen, err := c.observe(parent, b, ref, false)
	return seen.Lifecycle, err
}
