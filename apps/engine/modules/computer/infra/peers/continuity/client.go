// Package continuity reads from Chat what the recovery of this launch concluded
// of the execution fence, for Computer's connector start.
package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// contract is the published Chat surface this peer uses.
type contract interface {
	Conclusion(context.Context, continuity.ConclusionRequest) (*continuity.ConclusionResponse, error)
}

type Client struct{ chat contract }

func New(owner *continuity.Server) *Client {
	return &Client{chat: owner}
}

// Fence is nil while nothing is concluded, which refuses a start.
func (p *Client) Fence() *connector.FenceRecovery {
	concluded, err := p.chat.Conclusion(context.Background(), continuity.ConclusionRequest{})
	if err != nil || !concluded.Concluded {
		return nil
	}
	return &connector.FenceRecovery{Status: concluded.Status, Code: concluded.Code, Held: concluded.Held}
}
