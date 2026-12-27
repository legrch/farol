package check

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

func finishing(mapping Mapping) invocation.Call[wire.ChatCheckFinish, *chatv1.OperationRecord] {
	return invocation.Call[wire.ChatCheckFinish, *chatv1.OperationRecord]{
		Request: "ChatCheckFinish", Response: "ChatOperationRecord", Ended: left[wire.ChatCheckFinish],
		Result: func(out *chatv1.OperationRecord) (any, error) { return mapping.Shown(out), nil },
	}
}

// Finish keeps how the page of the check ended. A count too large for int64
// becomes negative, which no record holds.
func (s *Server) Finish(ctx context.Context, in *chatv1.CheckFinish) (*chatv1.OperationRecord, error) {
	answer, err := s.checks.Finish(ctx, service.FinishCommand{ID: in.GetOperationId(), Result: operation.Result{
		State: operation.State(in.GetState()), Code: in.GetCode(), Deltas: int64(in.GetDeltaCount()), Characters: int64(in.GetObservedCharacters())}})
	if err != nil {
		return nil, err
	}
	return s.mapping.Record(answer.Record), nil
}
