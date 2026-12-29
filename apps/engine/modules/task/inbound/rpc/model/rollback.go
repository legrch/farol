package model

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var rolling = invocation.Call[wire.Empty, *taskv1.ModelRolledBack]{
	Request: "Empty", Response: "TaskModelRolledBack", Ended: func(*wire.Empty) error { return context.Canceled },
}

func (s *Server) Rollback(ctx context.Context, _ *taskv1.ModelRollback) (*taskv1.ModelRolledBack, error) {
	result, err := s.owner.Rollback(ctx, app.RollbackCommand{})
	if err != nil {
		return nil, err
	}
	answer := &taskv1.ModelRolledBack{Status: result.Status}
	if result.Status == "done" {
		answer.ProviderBlockRestored = &result.Block
		answer.ProviderSelectionRestored = &result.Selection
	} else {
		answer.Code = &result.Code
	}
	return answer, nil
}
