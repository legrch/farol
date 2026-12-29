package delegation

import (
	"context"

	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	observationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/observation"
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

func (g *Ingress) Observation(ctx context.Context, req ObservationRequest) (*observationct.Response, error) {
	return enter(ctx, g, retainedRead, func() (*observationct.Response, error) {
		limit := req.Limit
		if limit == 0 {
			limit = 32
		}
		out, err := g.observation.Read(ctx, observationct.Request{TaskID: g.scope.TaskID, DispatchID: req.DispatchID, Cursor: observationct.Cursor{StreamID: req.Cursor.StreamID, Generation: req.Cursor.Generation, Sequence: req.Cursor.Sequence}, Limit: limit, IncludeResult: req.IncludeResult})
		if err != nil {
			return nil, err
		}
		if out.TaskID != g.scope.TaskID || out.DispatchID != req.DispatchID {
			return nil, &Failure{Code: "TASK_IDENTITY_MISMATCH"}
		}
		return out, nil
	})
}

func (g *Ingress) dispatch(ctx context.Context, req DispatchRequest, includeResult bool) (*DispatchResponse, error) {
	out, err := g.Observation(ctx, ObservationRequest{DispatchID: req.DispatchID, Limit: 1, IncludeResult: includeResult})
	if err != nil {
		return nil, err
	}
	lifecycle := controlct.Lifecycle(out.Lifecycle)
	switch lifecycle {
	case controlct.Unknown, controlct.Running, controlct.Completed, controlct.Failed, controlct.Interrupted, controlct.NeedsInput, controlct.Refused:
	default:
		return nil, &Failure{Code: "TASK_OUTCOME_UNKNOWN"}
	}
	return &DispatchResponse{TaskID: out.TaskID, DispatchID: out.DispatchID, Reference: controlct.Reference{SessionID: out.Reference.SessionID, ThreadID: out.Reference.ThreadID, TurnID: out.Reference.TurnID, InvocationID: out.Reference.InvocationID}, Lifecycle: lifecycle, Pending: out.Pending, Retained: out.Retained, Text: out.Result, ResultEvidence: out.ResultEvidence, Delivery: out.Delivery}, nil
}
