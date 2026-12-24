package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// drain ends new work and answers what is still running.
func drain(service *owner.Service) envelope.Method {
	return effect("Empty", func(ctx context.Context, _ wire.Empty) (*envelope.Outcome, error) {
		result, err := service.Drain(ctx, owner.DrainCommand{})
		if err != nil {
			return refusal(err)
		}
		return envelope.ShapedResult("TaskRegistryDrained", wire.TaskRegistryDrained{Revision: envelope.Decimal(result.Revision), Running: tasks(result.Running)}, nil)
	})
}
