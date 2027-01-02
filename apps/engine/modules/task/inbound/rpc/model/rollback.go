package model

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var rolling = invocation.Call[wire.Empty, *task.ModelRolledBack]{
	Response: "TaskModelRolledBack",
}

func (s *Server) Rollback(ctx context.Context, _ *task.ModelRollback) (*task.ModelRolledBack, error) {
	result, err := s.owner.RollbackModel(ctx)
	if err != nil {
		return nil, err
	}
	answer := &task.ModelRolledBack{Status: result.Status}
	if result.Status == "done" {
		answer.ProviderBlockRestored = &result.Block
		answer.ProviderSelectionRestored = &result.Selection
	} else {
		answer.Code = &result.Code
	}
	return answer, nil
}
