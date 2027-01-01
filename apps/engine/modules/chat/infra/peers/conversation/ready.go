package conversation

import "context"

func (p *Client) Ready(ctx context.Context) bool {
	return p != nil && p.computer != nil && p.computer.Ready(ctx)
}
