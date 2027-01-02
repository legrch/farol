package registry

import (
	"context"

	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var reading = stated[wire.Empty]()

// Read answers the whole state.
func (s *Server) Read(ctx context.Context, _ *chat.RegistryRead) (*chat.RegistryState, error) {
	result, err := s.tasks.ReadRegistry(ctx)
	if err != nil {
		return nil, err
	}
	return state(result.State), nil
}
