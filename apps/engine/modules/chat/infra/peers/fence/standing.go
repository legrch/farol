package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (p *Client) Standing(ctx context.Context) (bool, error) {
	standing, err := p.computer.Standing(ctx, fence.StandingRequest{})
	if err != nil {
		return false, err
	}
	return standing.Recorded, nil
}
