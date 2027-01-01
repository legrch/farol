package intent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (p *Client) Withdraw(ctx context.Context, operation string, receipt peer.ReadReceipt) error {
	_, err := p.computer.Withdraw(ctx, intent.WithdrawRequest{OperationID: operation, Receipt: intent.Receipt(receipt)})
	return err
}
