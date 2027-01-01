package conversation

import "context"

func (c *Server) Ready(ctx context.Context) bool {
	return c != nil && c.owner != nil && c.owner.Ready(ctx)
}
