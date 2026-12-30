package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ControlCommand selects Continue, Resume, Message or Cancel for a Task
// through its legacy, unguarded target.
type ControlCommand struct {
	OperationID, TaskID, Message string
	Action                       task.Action
}

// ControlResult is the receipt of one admitted Control operation.
type ControlResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}

// Control distinguishes active Message/Cancel from terminal Continue/Resume.
func (s *Service) Control(ctx context.Context, req ControlCommand) (*ControlResult, error) {
	out, err := s.control(ctx, mutationCommand(req), "")
	if err != nil {
		return nil, err
	}
	return (*ControlResult)(out), nil
}
