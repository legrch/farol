package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var observing = altered[wire.TaskRegistryObserve]("TaskRegistryObserve")

// Observe takes exactly one fact about a task.
func (s *Server) Observe(ctx context.Context, in *chatv1.RegistryObserve) (*chatv1.RegistryChange, error) {
	cmd, ok := fact(in)
	if !ok {
		return nil, errRequest
	}
	result, err := s.tasks.Observe(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return change(result.Change), nil
}

// fact reads the one fact of a request; a request with none or with two has no
// meaning.
func fact(in *chatv1.RegistryObserve) (owner.ObserveCommand, bool) {
	cmd := owner.ObserveCommand{ID: in.GetTaskId(), TurnID: in.GetTurnId()}
	facts := 0
	if in.Window != nil {
		opened := in.GetWindow() == "opened"
		cmd.Opened, facts = &opened, facts+1
	}
	if in.Activity != nil {
		activity := conversation.Activity(in.GetActivity())
		cmd.Activity, facts = &activity, facts+1
	}
	if conversation := in.GetConversation(); conversation != nil {
		url := conversation.GetUrl()
		cmd.Conversation, facts = &url, facts+1
	}
	if report := in.GetContext(); report != nil {
		cmd.Context, facts = &conversation.ContextSummary{Presence: conversation.Cleared}, facts+1
		if held := report.GetSummary(); held != nil {
			cmd.Context = continuity(held)
		}
	}
	return cmd, facts == 1
}

func continuity(context *chatv1.RegistryContext) *conversation.ContextSummary {
	return &conversation.ContextSummary{
		Presence: conversation.Reported, Epoch: context.GetEpoch(), Phase: conversation.ContextStage(context.GetPhase()),
		Source: conversation.Source(context.GetSource()), Code: context.GetCode(),
	}
}
