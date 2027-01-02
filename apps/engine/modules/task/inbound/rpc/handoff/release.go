package handoff

import (
	"context"

	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var releasing = invocation.Call[wire.TaskHandoffRelease, *taskv1.HandoffReleased]{
	Response: "TaskHandoffReleased",
	Ended:    ended[wire.TaskHandoffRelease],
}

func (o *Owner) Release(ctx context.Context, in *taskv1.HandoffRelease) (*taskv1.HandoffReleased, error) {
	if in.GetOperationId() != invocation.Operation(ctx) {
		return nil, domain.ErrInvalid
	}
	done, err := o.owned.ReleaseHandoff(ctx, ownersvc.ReleaseHandoffCommand{Target: task.Release{
		TaskID:      in.GetTaskId(),
		OperationID: in.GetOperationId(),
		Binding:     in.GetBinding(),
		Revision:    in.GetRevision(),
	}})
	if err != nil {
		return nil, err
	}
	return &taskv1.HandoffReleased{ReleasedAt: timestamp(done.ReleasedAt)}, nil
}
