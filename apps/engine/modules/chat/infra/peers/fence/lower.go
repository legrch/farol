package fence

import (
	"context"

	fencepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (p *Client) Lower(ctx context.Context, operation string) error {
	_, err := p.computer.Lower(ctx, fencepeer.LowerRequest{OperationID: operation})
	return err
}
