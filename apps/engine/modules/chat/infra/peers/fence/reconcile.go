package fence

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	fencepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (p *Client) Reconcile(ctx context.Context, open []clientport.FencedSummary) error {
	unresolved := make([]fencepeer.Phase, len(open))
	for i, summary := range open {
		unresolved[i] = fencepeer.Phase{
			OperationID: summary.OperationID,
			TaskID:      summary.TaskID,
		}
	}
	_, err := p.computer.Reconcile(ctx, fencepeer.ReconcileRequest{Unresolved: unresolved})
	return err
}
