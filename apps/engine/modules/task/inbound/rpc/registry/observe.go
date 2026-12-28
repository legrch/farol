package registry

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
)

var observing = altered[wire.TaskRegistryObserve]("TaskRegistryObserve")

// Observe takes exactly one fact about a task.
func (s *Server) Observe(ctx context.Context, in *taskv1.RegistryObserve) (*taskv1.RegistryChange, error) {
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
func fact(in *taskv1.RegistryObserve) (owner.ObserveCommand, bool) {
	cmd := owner.ObserveCommand{ID: in.GetTaskId(), TurnID: in.GetTurnId()}
	facts := 0
	if in.Window != nil {
		opened := in.GetWindow() == "opened"
		cmd.Opened, facts = &opened, facts+1
	}
	if in.Activity != nil {
		activity := registry.Activity(in.GetActivity())
		cmd.Activity, facts = &activity, facts+1
	}
	if conversation := in.GetConversation(); conversation != nil {
		url := conversation.GetUrl()
		cmd.Conversation, facts = &url, facts+1
	}
	if report := in.GetAgent(); report != nil {
		cmd.Agent, facts = &registry.AgentSummary{Presence: registry.Cleared}, facts+1
		if held := report.GetSummary(); held != nil {
			cmd.Agent = summary(held)
		}
	}
	if report := in.GetContext(); report != nil {
		cmd.Context, facts = &registry.ContextSummary{Presence: registry.Cleared}, facts+1
		if held := report.GetSummary(); held != nil {
			cmd.Context = continuity(held)
		}
	}
	return cmd, facts == 1
}

func summary(agent *taskv1.RegistryAgent) *registry.AgentSummary {
	return &registry.AgentSummary{
		Presence: registry.Reported, Phase: registry.AgentPhase(agent.GetPhase()), WorkspaceID: agent.GetWorkspaceId(),
		Delivery: registry.Delivery(agent.GetParentDelivery()), Enforcement: registry.Enforcement(agent.GetWorkspaceEnforcement()),
		ResultAvailable: agent.GetResultAvailable(), Binding: agent.GetAssignmentBindingSha256(),
		Observation: registry.Observation(agent.GetObservation()),
	}
}

func continuity(context *taskv1.RegistryContext) *registry.ContextSummary {
	return &registry.ContextSummary{
		Presence: registry.Reported, Epoch: context.GetEpoch(), Phase: registry.ContextStage(context.GetPhase()),
		Source: registry.Source(context.GetSource()), Code: context.GetCode(),
	}
}
