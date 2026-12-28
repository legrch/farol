package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var draining = invocation.Call[wire.Empty, *taskv1.RegistryDrained]{
	Request: "Empty", Response: "TaskRegistryDrained", Ended: ended[wire.Empty],
	Result: func(out *taskv1.RegistryDrained) (any, error) {
		return wire.TaskRegistryDrained{Revision: envelope.Decimal(out.GetRevision())}, nil
	},
}

// Drain ends new work and answers the last revision.
func (s *Server) Drain(ctx context.Context, _ *taskv1.RegistryDrain) (*taskv1.RegistryDrained, error) {
	result, err := s.tasks.Drain(ctx, owner.DrainCommand{})
	if err != nil {
		return nil, err
	}
	return &taskv1.RegistryDrained{Revision: result.Revision}, nil
}
