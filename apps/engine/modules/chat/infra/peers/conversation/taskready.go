package conversation

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
)

var _ peerport.TaskSetup = (*Client)(nil)

func (p *Client) TaskReady(ctx context.Context) bool {
	return p != nil && p.computer != nil && p.computer.Ready(ctx)
}
