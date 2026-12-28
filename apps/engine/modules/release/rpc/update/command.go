package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	releasev1 "github.com/legrch/farol/gen/release/v1"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/pkg/invocation"
	"google.golang.org/protobuf/proto"
)

// shaped is a method whose request and answer have these shapes on the wire.
func shaped[Body any, Out proto.Message](request, response string) invocation.Call[Body, Out] {
	return invocation.Call[Body, Out]{Request: request, Response: response, Ended: ended[Body]}
}

// completing is a method that answers nothing.
func completing[Body any](request string) invocation.Call[Body, *releasev1.UpdateCompleted] {
	return shaped[Body, *releasev1.UpdateCompleted](request, "Empty")
}

// bound is ctx until the deadline that the request names, which lies ahead and no
// further than exchange.MaxWait.
func bound(ctx context.Context, deadlineMillis uint64) (context.Context, context.CancelFunc, error) {
	until, err := exchange.Deadline(deadlineMillis)
	if err != nil {
		return nil, nil, errRequest
	}
	bounded, cancel := context.WithDeadline(ctx, until)
	return bounded, cancel, nil
}

// command waits for one command of the opened updater. The deadline bounds only the
// wait for the answer: the command goes on, and status tells.
func (s *Server) command(ctx context.Context, deadlineMillis uint64, run func(context.Context, *owner.Service) error) error {
	bounded, cancel, err := bound(ctx, deadlineMillis)
	if err != nil {
		return err
	}
	defer cancel()
	updater, err := s.updater.Opened()
	if err != nil {
		return err
	}
	return run(bounded, updater)
}

// complete is command for one that answers nothing.
func (s *Server) complete(ctx context.Context, deadlineMillis uint64, run func(context.Context, *owner.Service) error) (*releasev1.UpdateCompleted, error) {
	if err := s.command(ctx, deadlineMillis, run); err != nil {
		return nil, err
	}
	return &releasev1.UpdateCompleted{}, nil
}
