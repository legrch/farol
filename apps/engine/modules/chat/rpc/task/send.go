package task

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var submitting = invocation.Call[wire.ChatTaskSubmit, *chatv1.TaskSubmitted]{
	Request: "ChatTaskSubmit", Response: "ChatTaskSubmitted", Ended: left[wire.ChatTaskSubmit],
	Result: func(out *chatv1.TaskSubmitted) (any, error) {
		answer := wire.ChatTaskSubmitted{Granted: out.GetGranted(), Code: out.Code}
		if send := out.GetSend(); send != nil {
			answer.Send = &wire.ChatTaskSend{Prompt: send.GetPrompt(), Files: shownFiles(send.GetFiles())}
		}
		if out.GetDropped() != nil {
			dropped := shownCancelled(out.GetDropped())
			answer.Dropped = &dropped
		}
		return answer, nil
	},
}

// Submit is the call a Send of attachments waits for.
func (s *Server) Submit(ctx context.Context, in *chatv1.TaskSubmit) (*chatv1.TaskSubmitted, error) {
	answer, err := s.tasks.Submit(ctx, service.SubmitCommand{ID: in.GetOperationId(), Facts: facts(in.GetFacts()), Saved: in.GetSaved()})
	if err != nil {
		return nil, err
	}
	out := &chatv1.TaskSubmitted{Granted: answer.Granted, Code: optional(answer.Verdict.Code)}
	if answer.Granted {
		out.Send = &chatv1.TaskSend{Prompt: answer.Message, Files: files(answer.Files)}
	}
	if answer.Dropped != nil {
		out.Dropped = cancelled(answer.Dropped)
	}
	return out, nil
}
