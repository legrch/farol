package update

import (
	"context"
	"errors"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var taking = shaped[wire.ReleaseUpdateNext, *releasev1.UpdateTaken]("ReleaseUpdateNext", "ReleaseUpdateNextResult")

// Next hands the one consumer the oldest effect, at most once, or nothing by its
// deadline. The desktop sends it beside open, so it waits for open and is refused
// only when none came in time.
func (s *Server) Next(ctx context.Context, in *releasev1.UpdateNext) (*releasev1.UpdateTaken, error) {
	bounded, cancel, err := bound(ctx, in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer cancel()
	next, err := s.updater.Next(bounded, owner.NextCommand{})
	switch {
	// Nothing was taken.
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return &releasev1.UpdateTaken{}, nil
	case err != nil:
		return nil, err
	}
	return &releasev1.UpdateTaken{Effect: outgoing(next.Effect)}, nil
}

// unsent is the refusal of next. An error that is none of the updater's own came
// after an effect may have been taken: it does not fit the wire, say. It is never
// handed out again, so the channel is over.
func unsent(lose func()) invocation.Failed {
	return func(err error) (*envelope.Outcome, error) {
		outcome, unknown := refusal(err)
		if unknown == nil {
			return outcome, nil
		}
		lose()
		return refusal(owner.ErrUnavailable)
	}
}
