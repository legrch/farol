package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ResumeExact guards the selected terminal dispatch in the existing snapshot
// and journal CAS. It resumes through task.Resume, never through ContinueExact.
func (s *Service) ResumeExact(ctx context.Context, req ResumeExactCommand) (*ResumeExactResult, error) {
	if !task.ID(req.ExpectedDispatchID) {
		return nil, task.ErrInvalid
	}
	out, err := s.control(ctx, mutationCommand{OperationID: req.OperationID, TaskID: req.TaskID, Message: req.Message, Action: task.Resume}, req.ExpectedDispatchID)
	if err != nil {
		return nil, err
	}
	return (*ResumeExactResult)(out), nil
}

// ResumeExactCommand is independent of ContinueExactCommand and legacy callers.
// The trusted Root supplies the selected Claude invocation and admission route.
type ResumeExactCommand struct {
	OperationID, TaskID, Message, ExpectedDispatchID string
}

// ResumeExactResult is the receipt of one admitted ResumeExact operation.
type ResumeExactResult struct {
	OperationID, TaskID string
	Receipt             task.Receipt
}
