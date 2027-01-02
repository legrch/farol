package task

import (
	"context"

	tasksvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var finishing = invocation.Call[wire.ChatTaskFinish, *chatv1.TaskFinished]{
	Response: "ChatTaskFinished",
	Ended:    left[wire.ChatTaskFinish],
}

// Finish keeps how the page of a granted Send ended. Each of the three things it
// keeps has its own answer. A count too large for int64 becomes negative, which
// no record holds.
func (s *Server) Finish(ctx context.Context, in *chatv1.TaskFinish) (*chatv1.TaskFinished, error) {
	command := tasksvc.FinishTaskCommand{
		ID:         in.GetOperationId(),
		State:      operation.State(in.GetState()),
		Code:       in.GetCode(),
		Deltas:     int64(in.GetDeltaCount()),
		Characters: int64(in.GetObservedCharacters()),
	}
	if page := in.GetPage(); page != nil {
		command.Page = &conversation.Shown{
			Routed:  page.GetRouted(),
			Address: page.Address,
		}
	}
	answer, err := s.tasks.FinishTask(ctx, command)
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
