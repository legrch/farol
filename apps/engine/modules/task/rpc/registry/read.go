package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

var reading = stated[wire.Empty]("Empty")

// Read answers the whole state.
func (s *Server) Read(ctx context.Context, _ *taskv1.RegistryRead) (*taskv1.RegistryState, error) {
	result, err := s.tasks.Read(ctx, owner.ReadQuery{})
	if err != nil {
		return nil, err
	}
	return state(result.State), nil
}
