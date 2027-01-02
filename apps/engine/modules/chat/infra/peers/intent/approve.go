package intent

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (p *Client) Approve(ctx context.Context, params peerport.ApproveParams) error {
	_, err := p.computer.Approve(ctx, intentpeer.ApproveRequest{
		OperationID:           params.Operation,
		Receipt:               intentpeer.Receipt(params.Receipt),
		ConfirmedPrincipalKey: params.Principal,
		State:                 params.Seen.State,
		Source:                params.Seen.Source,
		PrincipalKey:          params.Seen.PrincipalKey,
		ObservedAtMillis:      params.Seen.ObservedAtMillis,
		ExpiresAtMillis:       params.Seen.ExpiresAtMillis,
	})
	return err
}
