package session

import (
	"context"

	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.Empty, *chat.SessionStatus]{
	Response: "CoreFreshStatus",
}

// Status reports what an earlier session left behind.
func (s *Server) Status(ctx context.Context, _ *chat.SessionStatusRequest) (*chat.SessionStatus, error) {
	out, err := s.owner.ReadSessionStatus(ctx)
	if err != nil {
		return nil, err
	}
	return &chat.SessionStatus{InterruptedCommand: out.Interrupted}, nil
}
