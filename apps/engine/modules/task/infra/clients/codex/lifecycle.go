package codex

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Lifecycle answers with the client.TurnFinder contract: Observe without a read
// of the turn's items.
func (c *Client) Lifecycle(parent context.Context, b task.Binding, ref task.Reference) (task.Lifecycle, error) {
	seen, err := c.observe(parent, b, ref, false)
	return seen.Lifecycle, err
}
