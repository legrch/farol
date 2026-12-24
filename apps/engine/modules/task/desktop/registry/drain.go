package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// drain ends new work and answers what is still running.
func drain(service *owner.Service) desktop.Method {
	return effect("Empty", func(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
		result, err := service.Drain(ctx, owner.DrainCommand{})
		if err != nil {
			return refusal(err)
		}
		return desktop.ShapedResult("TaskRegistryDrained", wire.TaskRegistryDrained{Revision: desktop.Decimal(result.Revision), Running: tasks(result.Running)}, nil)
	})
}
