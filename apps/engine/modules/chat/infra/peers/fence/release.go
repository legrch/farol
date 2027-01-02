package fence

import (
	"context"

	fencepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (p *Client) Release(ctx context.Context, task string) error {
	_, err := p.computer.Release(ctx, fencepeer.ReleaseRequest{TaskID: task})
	return err
}
