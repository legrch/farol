package turn

import (
	"context"

	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// StateQuery asks for the live state of a retained turn.
type StateQuery struct{ Handle string }

type StateResult struct {
	Binding turn.TurnBinding
	State   domainconversation.State
}

// State reads the live state of a retained turn.
func (s *Service) State(ctx context.Context, query StateQuery) (*StateResult, error) {
	binding, state, err := s.parts.Turns.State(ctx, query.Handle)
	if err != nil {
		return nil, err
	}
	return &StateResult{Binding: binding, State: state}, nil
}
