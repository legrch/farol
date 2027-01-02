package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The reads pass on capability.ErrBusy, after which the same read may be asked
// again.

// ReadTurnQuery asks for the result of a retained turn.
type ReadTurnQuery struct {
	Handle string
}

type ReadTurnResult struct {
	Binding turn.TurnBinding
	Result  conversation.Result
}

// ReadTurn reads the result of a turn that has ended.
func (s *Service) ReadTurn(ctx context.Context, q ReadTurnQuery) (*ReadTurnResult, error) {
	reading, err := s.parts.Turns.Read(ctx, q.Handle)
	if err != nil {
		return nil, err
	}
	binding, result := reading.Binding, reading.Result
	return &ReadTurnResult{
		Binding: binding,
		Result:  result,
	}, nil
}
