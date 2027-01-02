package handoff

import (
	"context"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var listing = invocation.Call[wire.TaskHandoffListRequest, *taskv1.HandoffList]{
	Response: "TaskHandoffList",
	Ended:    ended[wire.TaskHandoffListRequest],
}

// List answers one page of the tasks.
func (s *Server) List(ctx context.Context, in *taskv1.HandoffListRequest) (*taskv1.HandoffList, error) {
	found, err := s.tasks.ListHandoffs(budgetcap.Ending(ctx, invocation.Ending(ctx)), handoffsvc.ListHandoffsQuery{
		Limit:  int(in.GetLimit()),
		Cursor: in.GetCursor(),
	})
	if err != nil {
		return nil, err
	}
	return page(found), nil
}

func page(r *handoffsvc.ListHandoffsResult) *taskv1.HandoffList {
	out := &taskv1.HandoffList{Next: optional(r.Next)}
	for _, found := range r.Rows {
		out.Rows = append(out.Rows, row(found))
	}
	return out
}
