package turn

import (
	"context"

	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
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
	return &ReadResult{Binding: held.binding, Result: *result}, nil
}

// EventsQuery asks for the frames of a retained turn that follow After.
type EventsQuery struct {
	Handle string
	After  uint64
}

type EventsResult struct{ Frames []stream.Frame }

func (s *Service) Events(ctx context.Context, query EventsQuery) (*EventsResult, error) {
	held, err := s.find(query.Handle)
	if err != nil {
		return nil, err
	}
	frames, err := held.live.Events(ctx, query.After)
	if err != nil {
		return nil, err
	}
	return &EventsResult{Frames: frames}, nil
}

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
