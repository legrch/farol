package intent

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (p *Client) Approve(ctx context.Context, operation string, receipt peerport.ReadReceipt, principal string, seen approval.AccountObservation) error {
	_, err := p.computer.Approve(ctx, intentpeer.ApproveRequest{
		OperationID:           operation,
		Receipt:               intentpeer.Receipt(receipt),
		ConfirmedPrincipalKey: principal,
		State:                 seen.State,
		Source:                seen.Source,
		PrincipalKey:          seen.PrincipalKey,
		ObservedAtMillis:      seen.ObservedAtMillis,
		ExpiresAtMillis:       seen.ExpiresAtMillis,
	})
	return err
}
