package route

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var approving = invocation.Call[wire.TaskCodexRouteApprove, *taskv1.CodexRouteAnswer]{
	Request: "TaskCodexRouteApprove", Response: "TaskCodexRouteAnswer", Ended: ended[wire.TaskCodexRouteApprove], Result: shown,
}

// Approve proves the chosen route and saves it. Only a saved one has a project
// and an end.
func (s *Server) Approve(ctx context.Context, in *taskv1.CodexRouteApprove) (*taskv1.CodexRouteAnswer, error) {
	result, err := s.routes.Approve(ctx, app.ApproveCommand{Choice: codex.Choice{WorkspaceID: in.GetWorkspaceId(), ProjectID: in.GetProjectId(),
		ThreadID: in.GetThreadId(), TurnID: in.GetTurnId(), Sandbox: in.GetSandbox()}})
	if err != nil {
		return nil, err
	}
	answer := said(result.Outcome)
	if result.Status == app.Done {
		expires := result.ExpiresAt.UnixMilli()
		answer.ProjectId, answer.ProjectRoot, answer.ExpiresAtMillis = &result.ProjectID, &result.ProjectRoot, &expires
	}
	return answer, nil
}
