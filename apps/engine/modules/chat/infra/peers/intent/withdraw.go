package intent

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (p *Client) Withdraw(ctx context.Context, params peerport.WithdrawParams) error {
	_, err := p.computer.Withdraw(ctx, intentpeer.WithdrawRequest{
		OperationID: params.Operation,
		Receipt:     intentpeer.Receipt(params.Receipt),
	})
	return err
}
