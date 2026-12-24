package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// observe takes exactly one fact about a task.
func observe(service *owner.Service) desktop.Method {
	return effect("TaskRegistryObserve", func(ctx context.Context, body wire.TaskRegistryObserve) (*desktop.Outcome, error) {
		cmd, ok := fact(body)
		if !ok {
			return desktop.InvalidRequest()
		}
		result, err := service.Observe(ctx, cmd)
		if err != nil {
			return refusal(err)
		}
		return change(result.Change)
	})
}

// fact reads the one fact of a request; a request with none or with two has no
// meaning.
func fact(body wire.TaskRegistryObserve) (owner.ObserveCommand, bool) {
	cmd := owner.ObserveCommand{ID: body.TaskId, TurnID: body.TurnId}
	facts := 0
	if body.Window != nil {
		opened := *body.Window == "opened"
		cmd.Opened, facts = &opened, facts+1
	}
	if body.Activity != nil {
		activity := registry.Activity(*body.Activity)
		cmd.Activity, facts = &activity, facts+1
	}
	if body.Conversation != nil {
		url := ""
		if body.Conversation.Url != nil {
			url = *body.Conversation.Url
		}
		cmd.Conversation, facts = &url, facts+1
	}
	if body.AgentStart != nil {
		cmd.AgentStart, facts = summary(*body.AgentStart), facts+1
	}
	if body.Agent != nil {
		cmd.Agent, facts = &registry.AgentSummary{Presence: registry.Cleared}, facts+1
		if body.Agent.Summary != nil {
			cmd.Agent = summary(*body.Agent.Summary)
		}
	}
	if body.Context != nil {
		cmd.Context, facts = &registry.ContextSummary{Presence: registry.Cleared}, facts+1
		if body.Context.Summary != nil {
			cmd.Context = continuity(*body.Context.Summary)
		}
	}
	return cmd, facts == 1
}
