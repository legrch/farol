package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

func finishing(mapping Mapping) invocation.Call[wire.ChatTaskFinish, *chatv1.TaskFinished] {
	return invocation.Call[wire.ChatTaskFinish, *chatv1.TaskFinished]{
		Request: "ChatTaskFinish", Response: "ChatTaskFinished", Ended: left[wire.ChatTaskFinish],
		Result: func(out *chatv1.TaskFinished) (any, error) {
			answer := wire.ChatTaskFinished{Removed: out.GetRemoved(), SavedFailure: out.SavedFailure, RecordFailure: out.RecordFailure}
			if out.GetSaved() != nil {
				saved := mapping.ShownSaved(out.GetSaved())
				answer.Saved = &saved
			}
			if out.GetRecord() != nil {
				record := mapping.ShownRecord(out.GetRecord())
				answer.Record = &record
			}
			return answer, nil
		},
	}
}

// Finish keeps how the page of a granted Send ended. Each of the three things it
// keeps has its own answer. A count too large for int64 becomes negative, which
// no record holds.
func (s *Server) Finish(ctx context.Context, in *chatv1.TaskFinish) (*chatv1.TaskFinished, error) {
	command := service.FinishCommand{ID: in.GetOperationId(), State: operation.State(in.GetState()), Code: in.GetCode(),
		Deltas: int64(in.GetDeltaCount()), Characters: int64(in.GetObservedCharacters())}
	if page := in.GetPage(); page != nil {
		command.Page = &client.Shown{Routed: page.GetRouted(), Address: page.Address}
	}
	answer, err := s.tasks.Finish(ctx, command)
	if err != nil {
		return nil, err
	}
	out := &chatv1.TaskFinished{Removed: answer.Removed}
	if answer.Saved != nil {
		out.Saved = s.mapping.Saved(*answer.Saved)
	}
	if answer.SavedErr != nil {
		status, _ := failed(answer.SavedErr)
		out.SavedFailure = &status
	}
	if answer.RecordErr != nil {
		status, _ := failed(answer.RecordErr)
		out.RecordFailure = &status
		return out, nil
	}
	out.Record = s.mapping.Record(answer.Record)
	return out, nil
}
