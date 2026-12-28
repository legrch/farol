package session

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var reading = invocation.Call[wire.Empty, *chatv1.SessionStatus]{
	Request: "Empty", Response: "CoreFreshStatus", Ended: ended[wire.Empty],
}

// Status reports what an earlier session left behind.
func (s *Server) Status(ctx context.Context, _ *chatv1.SessionStatusRequest) (*chatv1.SessionStatus, error) {
	out, err := s.owner.Status(ctx, app.StatusQuery{})
	if err != nil {
		return nil, err
	}
	return &chatv1.SessionStatus{InterruptedCommand: out.Interrupted}, nil
}
