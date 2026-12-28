package launch

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var draining = invocation.Call[wire.Empty, *computerv1.LaunchDrainResponse]{
	Request: "Empty", Response: "Empty", Ended: ended[wire.Empty],
}

// Drain takes the fence alone for an update and keeps it.
func (s *Server) Drain(ctx context.Context, _ *computerv1.LaunchDrainRequest) (*computerv1.LaunchDrainResponse, error) {
	if _, err := s.held.Drain(ctx, fence.DrainCommand{}); err != nil {
		return nil, err
	}
	return &computerv1.LaunchDrainResponse{}, nil
}
