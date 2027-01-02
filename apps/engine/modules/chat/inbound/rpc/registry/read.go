package registry

import (
	"context"

	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var reading = stated[wire.Empty]()

// Read answers the whole state.
func (s *Server) Read(ctx context.Context, _ *chatv1.RegistryRead) (*chatv1.RegistryState, error) {
	result, err := s.tasks.ReadRegistry(ctx)
	if err != nil {
		return nil, err
	}
	return state(result.State), nil
}
