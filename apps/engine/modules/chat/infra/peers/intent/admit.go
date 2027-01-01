package intent

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
)

func (p *Client) Admit(ctx context.Context, admission peer.ReadAdmission) (peer.ReadReceipt, error) {
	out, err := p.computer.Admit(ctx, intent.AdmitRequest{OperationID: admission.OperationID, Publication: intent.Publication(admission.Publication),
		SessionID: admission.SessionID, TaskID: admission.TaskID, TurnID: admission.TurnID, WorkspaceID: admission.Workspace, Digest: admission.Digest})
	if err != nil {
		return peer.ReadReceipt{}, err
	}
	return peer.ReadReceipt(out.Receipt), nil
}
