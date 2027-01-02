package handoff

import (
	"context"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var continuing = following()

// Continue starts the next turn of a task.
func (s *Server) Continue(ctx context.Context, in *taskv1.HandoffFollow) (*taskv1.HandoffMutation, error) {
	next, err := s.tasks.ContinueHandoff(budgetcap.Ending(ctx, invocation.Ending(ctx)), handoffsvc.ContinueHandoffCommand(follow(ctx, in)))
	if err != nil {
		return nil, err
	}
	return mutation(next.TaskID, next.DispatchID, next.Accepted, next.Receipt), nil
}
