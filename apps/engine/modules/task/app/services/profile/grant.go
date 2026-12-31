package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// asking is the authority of one turn under a grant, for an operation or for a
// read.
func (s *Service) asking(grant *capability.HandoffGrant, taskID, operation string) authority {
	return authority{profile: s, grant: grant, taskID: taskID, operation: operation}
}

// unsent says the operation is the one the task is running and nothing of it has
// passed the write boundary yet.
func (s *Service) unsent(taskID, operation string) bool {
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	record := s.tasks[taskID]
	return operation != "" && record != nil && record.served != nil && record.served.operation == operation && !record.served.sent.Load()
}

// asked asks the caller of an operation. One that is no longer claimed has
// nobody to ask, and is refused.
func (s *Service) asked(ctx context.Context, operation string) error {
	if operation == "" {
		return nil
	}
	s.d.Gate.Lock()
	caller := s.callers[operation]
	s.d.Gate.Unlock()
	if caller == nil {
		return task.ErrUnavailable
	}
	return caller(ctx)
}
