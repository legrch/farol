package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

type StepsQuery struct{ Command conversation.Command }

// StepsResult is what the desktop does for a command, in order.
type StepsResult struct{ Steps []conversation.Step }

// Steps judges a command over the committed tasks and changes nothing, also
// before an open, when no task is held.
func (s *Service) Steps(_ context.Context, query StepsQuery) (*StepsResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	steps, err := s.state.Steps(query.Command)
	if err != nil {
		return nil, err
	}
	return &StepsResult{steps}, nil
}
