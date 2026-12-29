package check

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var finishing = invocation.Call[wire.ChatCheckFinish, *chatv1.CheckFinished]{
	Request: "ChatCheckFinish", Response: "ChatCheckFinished", Ended: left[wire.ChatCheckFinish],
}

// Finish keeps how the page of the check ended. A count too large for int64
// becomes negative, which no record holds.
func (s *Server) Finish(ctx context.Context, in *chatv1.CheckFinish) (*chatv1.CheckFinished, error) {
	page := check.Page{
		Phase: in.GetPhase(), Event: in.GetEvent(), NotDispatched: in.GetNotDispatched(),
		Deltas: int64(in.GetDeltaCount()), Characters: int64(in.GetObservedCharacters())}
	answer, err := s.checks.Finish(ctx, service.FinishCommand{ID: in.GetOperationId(), Page: page, IntentRefused: in.GetIntentRefused()})
	if err != nil {
		return nil, err
	}
	out := &chatv1.CheckFinished{Record: s.record(answer.Record)}
	if answer.Cause != "" {
		out.Cause = &answer.Cause
	}
	return out, nil
}
