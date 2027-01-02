package claude

import (
	"context"
	"errors"

	claudesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/claude"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.ComputerClaudeObserveRequest, *computerv1.ClaudeState]{
	Response: "ComputerClaudeState",
}

func (s *Server) Observe(ctx context.Context, in *computerv1.ClaudeObserveRequest) (*computerv1.ClaudeState, error) {
	until, err := exchange.Deadline(in.GetDeadlineMillis())
	if err != nil {
		return nil, invocation.ErrRequest
	}
	waiting, done := context.WithDeadline(ctx, until)
	defer done()
	result, err := s.observer.ObserveClaude(waiting, claudesvc.ObserveClaudeQuery{Generation: in.GetAfter()})
	if errors.Is(err, context.DeadlineExceeded) {
		result, err = s.observer.ObserveClaude(ctx, claudesvc.ObserveClaudeQuery{})
	}
	if err != nil {
		return nil, err
	}
	state := result.State
	out := &computerv1.ClaudeState{
		Generation:          state.Generation,
		State:               string(state.Phase),
		Commands:            state.Commands,
		CommandsUnconfirmed: state.CommandsUnconfirmed,
	}
	if state.Code != "" {
		out.Code = &state.Code
	}
	return out, nil
}
