package fence

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	fencepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (p *Client) Raise(ctx context.Context, params clientport.RaiseParams) error {
	_, err := p.computer.Raise(ctx, fencepeer.RaiseRequest{Phase: fencepeer.Phase{
		OperationID: params.OperationID,
		TaskID:      params.TaskID,
	}})
	return err
}
