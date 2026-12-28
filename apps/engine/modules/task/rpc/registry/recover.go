package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

var recovering = stated[wire.Empty]("Empty")

// RecoverContexts answers the state once the tasks show their contexts. It may
// wait for the execution fence, so it is served beside other requests, and its
// answer may leave after a later revision's.
func (s *Server) RecoverContexts(ctx context.Context, _ *taskv1.ContextRecover) (*taskv1.RegistryState, error) {
	result, err := s.tasks.RecoverContexts(ctx, owner.RecoverContextsCommand{})
	if err != nil {
		return nil, err
	}
	return state(result.State), nil
}
