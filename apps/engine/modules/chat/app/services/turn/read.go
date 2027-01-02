package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The reads pass on capability.ErrBusy, after which the same read may be asked
// again.

// ReadQuery asks for the result of a retained turn.
type ReadQuery struct {
	Handle string
}

type ReadResult struct {
	Binding turn.TurnBinding
	Result  conversation.Result
}

// Read reads the result of a turn that has ended.
func (s *Service) Read(ctx context.Context, q ReadQuery) (*ReadResult, error) {
	reading, err := s.parts.Turns.Read(ctx, q.Handle)
	if err != nil {
		return nil, err
	}
	binding, result := reading.Binding, reading.Result
	return &ReadResult{
		Binding: binding,
		Result:  result,
	}, nil
}
