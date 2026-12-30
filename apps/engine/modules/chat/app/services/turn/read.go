package turn

import (
	"context"

	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The reads pass on capability.ErrBusy, after which the same read may be asked
// again.

// ReadQuery asks for the result of a retained turn.
type ReadQuery struct{ Handle string }

type ReadResult struct {
	Binding turn.TurnBinding
	Result  domainconversation.Result
}

// Read reads the result of a turn that has ended.
func (s *Service) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	held, err := s.find(query.Handle)
	if err != nil {
		return nil, err
	}
	result, err := held.live.Result(ctx)
	if err != nil {
		return nil, err
	}
	if result == nil || result.Binding != held.binding {
		return nil, turn.Correlation
	}
	return &ReadResult{Binding: held.binding, Result: *result}, nil
}
