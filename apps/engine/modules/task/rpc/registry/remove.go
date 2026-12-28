package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var deleting = invocation.Call[wire.TaskContextDelete, *taskv1.ContextDeletion]{
	Request: "TaskContextDelete", Response: "TaskContextDeletion", Ended: ended[wire.TaskContextDelete],
	Result: func(out *taskv1.ContextDeletion) (any, error) {
		return wire.TaskContextDeletion{Status: out.GetStatus()}, nil
	},
}

// DeleteContext removes the context of a task that is gone. It may wait as
// recovery does.
func (s *Server) DeleteContext(ctx context.Context, in *taskv1.ContextDelete) (*taskv1.ContextDeletion, error) {
	result, err := s.tasks.DeleteContext(ctx, owner.DeleteContextCommand{ID: in.GetTaskId()})
	if err != nil {
		return nil, err
	}
	status := "failed"
	if result.Deleted {
		status = "deleted"
	}
	return &taskv1.ContextDeletion{Status: status}, nil
}
