package fence

import (
	"context"

	fencepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (p *Client) Raise(ctx context.Context, operation, task string) error {
	_, err := p.computer.Raise(ctx, fencepeer.RaiseRequest{Phase: fencepeer.Phase{
		OperationID: operation,
		TaskID:      task,
	}})
	return err
}
