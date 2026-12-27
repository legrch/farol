package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// recovery answers the state once the tasks show their contexts. It may wait for
// the execution fence, so it is served beside other requests, and its answer may
// leave after a later revision's.
func recovery(service *owner.Service) envelope.Method {
	method := effect("Empty", func(ctx context.Context, _ wire.Empty) (*envelope.Outcome, error) {
		result, err := service.RecoverContexts(ctx, owner.RecoverContextsCommand{})
		if err != nil {
			return refusal(err)
		}
		return state(result.State)
	})
	method.Concurrent = true
	return method
}

// deletion removes the context of a task that is gone. It may wait as recovery
// does.
func deletion(service *owner.Service) envelope.Method {
	method := effect("TaskContextDelete", func(ctx context.Context, body wire.TaskContextDelete) (*envelope.Outcome, error) {
		result, err := service.DeleteContext(ctx, owner.DeleteContextCommand{ID: body.TaskId})
		if err != nil {
			return refusal(err)
		}
		status := "failed"
		if result.Deleted {
			status = "deleted"
		}
		return envelope.ShapedResult("TaskContextDeletion", wire.TaskContextDeletion{Status: status}, nil)
	})
	method.Concurrent = true
	return method
}
