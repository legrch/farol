package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
)

func (p *Client) Reconcile(ctx context.Context, open []client.FencedSummary) error {
	unresolved := make([]fence.Phase, len(open))
	for i, summary := range open {
		unresolved[i] = fence.Phase{OperationID: summary.OperationID, TaskID: summary.TaskID}
	}
	_, err := p.computer.Reconcile(ctx, fence.ReconcileRequest{Unresolved: unresolved})
	return err
}
