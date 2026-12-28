package delegation

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var paging = invocation.Call[wire.TaskRoutedObservationRequest, *taskv1.DelegationObservation]{
	Request: "TaskRoutedObservationRequest", Response: "TaskObservation", Ended: ended[wire.TaskRoutedObservationRequest],
}

// Observation answers one page of what was observed of a dispatch.
func (s *Server) Observation(ctx context.Context, in *taskv1.DelegationRoutedObservation) (*taskv1.DelegationObservation, error) {
	asked := in.GetRequest()
	turn, err := s.turns.turn(ctx, in.GetHandleId())
	if err != nil {
		return nil, err
	}
	found, err := turn.Observation(ctx, ObservationRequest{
		DispatchID: asked.GetDispatchId(), Limit: int(asked.GetLimit()), IncludeResult: asked.GetIncludeResult(),
		Cursor: Cursor{StreamID: asked.GetCursor().GetStreamId(), Generation: asked.GetCursor().GetGeneration(), Sequence: asked.GetCursor().GetSequence()},
	})
	if err != nil {
		return nil, err
	}
	return observation(found), nil
}
