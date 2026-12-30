package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var deleting = invocation.Call[wire.TaskContextDelete, *chatv1.ContextDeletion]{
	Request: "TaskContextDelete", Response: "TaskContextDeletion", Ended: ended[wire.TaskContextDelete],
}

// DeleteContext removes the context of a task that is gone. It may wait as
// recovery does.
func (s *Server) DeleteContext(ctx context.Context, in *chatv1.ContextDelete) (*chatv1.ContextDeletion, error) {
	result, err := s.tasks.DeleteContext(ctx, owner.DeleteContextCommand{ID: in.GetTaskId()})
	if err != nil {
		return nil, err
	}
	status := "failed"
	if result.Deleted {
		status = "deleted"
	}
	return &chatv1.ContextDeletion{Status: status}, nil
}
