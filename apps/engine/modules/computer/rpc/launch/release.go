package launch

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var releasing = invocation.Call[wire.Empty, *computerv1.LaunchReleaseResponse]{
	Request: "Empty", Response: "Empty", Ended: ended[wire.Empty],
}

// Release gives the drain up.
func (s *Server) Release(ctx context.Context, _ *computerv1.LaunchReleaseRequest) (*computerv1.LaunchReleaseResponse, error) {
	if _, err := s.held.Release(ctx, fence.ReleaseKeptCommand{}); err != nil {
		return nil, err
	}
	return &computerv1.LaunchReleaseResponse{}, nil
}
