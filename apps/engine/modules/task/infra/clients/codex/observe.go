package codex

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

func (c *Client) Observe(parent context.Context, input clientport.ObserveParams) (clientport.Observation, error) {
	b, ref := input.Binding, input.At

	return c.observe(parent, b, ref, true)
}
