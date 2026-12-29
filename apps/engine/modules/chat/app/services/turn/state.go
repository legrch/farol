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

// State reads the exact live owner. It is a projection, never a Send grant, a
// delivery acknowledgement or a claim about the page.
func (s *Service) State(ctx context.Context, query StateQuery) (*StateResult, error) {
	held, err := s.find(query.Handle)
	if err != nil {
		return nil, err
	}
	out := &StateResult{Binding: held.binding}
	err = held.live.WithConversation(ctx, func(state domainconversation.State) error {
		out.State = state
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
