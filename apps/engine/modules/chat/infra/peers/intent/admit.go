package intent

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (p *Client) Admit(ctx context.Context, admission peerport.ReadAdmission) (peerport.ReadReceipt, error) {
	out, err := p.computer.Admit(ctx, intentpeer.AdmitRequest{
		OperationID: admission.OperationID,
		Publication: intentpeer.Publication(admission.Publication),
		SessionID:   admission.SessionID,
		TaskID:      admission.TaskID,
		TurnID:      admission.TurnID,
		WorkspaceID: admission.Workspace,
		Digest:      admission.Digest,
	})
	if err != nil {
		return peerport.ReadReceipt{}, err
	}
	return peerport.ReadReceipt(out.Receipt), nil
}
