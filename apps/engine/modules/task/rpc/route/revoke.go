package route

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var revoking = invocation.Call[wire.Empty, *taskv1.CodexRouteAnswer]{
	Request: "Empty", Response: "TaskCodexRouteAnswer", Ended: ended[wire.Empty], Result: shown,
}

// Revoke forgets the route.
func (s *Server) Revoke(ctx context.Context, _ *taskv1.CodexRouteRevoke) (*taskv1.CodexRouteAnswer, error) {
	result, err := s.routes.Revoke(ctx, app.RevokeCommand{})
	if err != nil {
		return nil, err
	}
	return said(result.Outcome), nil
}
