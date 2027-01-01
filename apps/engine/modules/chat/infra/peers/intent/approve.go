package intent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (p *Client) Approve(ctx context.Context, operation string, receipt peer.ReadReceipt, principal string, seen approval.AccountObservation) error {
	_, err := p.computer.Approve(ctx, intent.ApproveRequest{OperationID: operation, Receipt: intent.Receipt(receipt), ConfirmedPrincipalKey: principal,
		State: seen.State, Source: seen.Source, PrincipalKey: seen.PrincipalKey, ObservedAtMillis: seen.ObservedAtMillis, ExpiresAtMillis: seen.ExpiresAtMillis})
	return err
}
