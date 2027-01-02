package registry

import (
	"context"

	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var recovering = stated[wire.Empty]()

// RecoverContexts answers the state once the tasks show their contexts. It may
// wait for the execution fence, so it is served beside other requests, and its
// answer may leave after a later revision's.
func (s *Server) RecoverContexts(ctx context.Context, _ *chatv1.ContextRecover) (*chatv1.RegistryState, error) {
	result, err := s.tasks.RecoverContexts(ctx, registrysvc.RecoverContextsCommand{})
	if err != nil {
		return nil, err
	}
	return state(result.State), nil
}
