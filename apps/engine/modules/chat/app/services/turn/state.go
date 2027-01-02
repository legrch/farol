package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ReadTurnStateQuery asks for the live state of a retained turn.
type ReadTurnStateQuery struct {
	Handle string
}

type ReadTurnStateResult struct {
	Binding turn.TurnBinding
	State   conversation.State
}

// ReadTurnState reads the live state of a retained turn.
func (s *Service) ReadTurnState(ctx context.Context, q ReadTurnStateQuery) (*ReadTurnStateResult, error) {
	stateResult, err := s.parts.Turns.State(ctx, q.Handle)
	if err != nil {
		return nil, err
	}
	binding, state := stateResult.Binding, stateResult.State
	return &ReadTurnStateResult{
		Binding: binding,
		State:   state,
	}, nil
}
