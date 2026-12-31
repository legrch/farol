package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// Stop stops the turn at work for the owner. It has the body of the connector's
// stop and its answer.
func (o *Owner) Stop(ctx context.Context, in *taskv1.HandoffStop) (*taskv1.HandoffStopped, error) {
	done, err := o.owned.Stop(ctx, owner.StopCommand{
		OperationID: invocation.Operation(ctx), DeadlineMillis: in.GetDeadlineMillis(), TaskID: in.GetTaskId(), DispatchID: in.GetDispatchId(),
	})
	if err != nil {
		return nil, err
	}
	return stopped((*handoff.StopResult)(done)), nil
}
