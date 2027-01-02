package registry

import (
	"context"

	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var draining = invocation.Call[wire.Empty, *chat.RegistryDrained]{
	Response: "TaskRegistryDrained",
}

// Drain ends new work and answers the last revision.
func (s *Server) Drain(ctx context.Context, _ *chat.RegistryDrain) (*chat.RegistryDrained, error) {
	result, err := s.tasks.DrainRegistry(ctx)
	if err != nil {
		return nil, err
	}
	return &chat.RegistryDrained{Revision: result.Revision}, nil
}
