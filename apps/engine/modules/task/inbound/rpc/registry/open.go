package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

var opening = stated[wire.Empty]("Empty")

// Open takes the stored tasks into this run and answers the whole state.
func (s *Server) Open(ctx context.Context, _ *taskv1.RegistryOpen) (*taskv1.RegistryState, error) {
	result, err := s.tasks.Open(ctx, owner.OpenCommand{})
	if err != nil {
		return nil, err
	}
	return state(result.State), nil
}
