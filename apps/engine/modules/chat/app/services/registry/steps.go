package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

type ReadTaskStepsQuery struct {
	Command conversation.Command
}

// ReadTaskStepsResult is what the desktop does for a command, in order.
type ReadTaskStepsResult struct {
	Steps []conversation.Step
}

// ReadTaskSteps judges a command over the committed tasks and changes nothing, also
// before an open, when no task is held.
func (s *Service) ReadTaskSteps(ctx context.Context, q ReadTaskStepsQuery) (*ReadTaskStepsResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if q.Command.Verb == conversation.CreateTask {
		q.Command.Ready = q.Command.Ready && s.ready(ctx)
	}
	steps, err := s.state.Steps(q.Command)
	if err != nil {
		return nil, err
	}
	return &ReadTaskStepsResult{steps}, nil
}
