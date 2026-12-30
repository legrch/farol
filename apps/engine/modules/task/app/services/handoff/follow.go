package handoff

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ErrDispatch refuses a change of another turn than the task is at.
var ErrDispatch = errors.New("TASK_DISPATCH_CHANGED")

// follow admits a message or a continue. A continue takes the folder again, under
// the next epoch of the task's admission.
func (s *Service) follow(ctx context.Context, grant *capability.HandoffGrant, effect *capability.HandoffEffect) (none capability.HandoffScope, err error) {
	found, err := s.find(ctx, grant, effect.TaskID)
	if err != nil {
		return none, err
	}
	if found, _, err = s.refresh(ctx, grant, found); err != nil {
		return none, task.ErrUnavailable // Nothing of this change is stored.
	}
	if err := s.allowed(ctx, grant, found, effect); err != nil {
		return none, err
	}
	turn := scope(grant, found.Task.Admission.Binding)
	if effect.Action == task.Continue {
		if err := s.idle(ctx, grant); err != nil {
			return none, err
		}
		turn.Turn.TaskEpoch++
		if turn.Turn.TurnID, err = s.d.IDs.New(); err != nil {
			return none, task.ErrUnavailable
		}
	}
	return turn, nil
}
