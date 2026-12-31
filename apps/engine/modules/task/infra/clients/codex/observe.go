package codex

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Client) Observe(parent context.Context, b task.Binding, ref task.Reference) (client.Observation, error) {
	return c.observe(parent, b, ref, true)
}
