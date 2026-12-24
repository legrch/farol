package registry

import (
	"strings"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// text is a stored string that is only shown, as the wire can carry it: the file
// may hold half of a surrogate pair, which no frame may, and it is shown as a
// replacement character. Identities and the address are never changed; the owner
// holds none that would need it.
func text(value string) string { return strings.ToValidUTF8(value, "\uFFFD") }

// optional leaves out what the state does not have.
func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func task(t owner.Task) wire.TaskRegistryTask {
	result := wire.TaskRegistryTask{
		TaskId: t.ID, SessionId: t.SessionID, TurnId: t.TurnID, Label: text(t.Label),
		RequestedModel: optional(text(t.RequestedModel)), ObservedModel: optional(text(t.ObservedModel)),
		RequestedMode: optional(text(t.RequestedMode)), ObservedMode: optional(text(t.ObservedMode)),
		HasComputer: t.HasComputer, Pinned: t.Pinned, Lifecycle: string(t.Lifecycle), TurnInFlight: t.TurnInFlight,
		ConversationUrl: optional(t.ConversationURL),
	}
	if agent := t.Agent; agent.Presence == registry.Reported {
		result.Agent = &wire.TaskRegistryAgent{
			AssignmentBindingSha256: optional(agent.Binding), Phase: string(agent.Phase),
			WorkspaceId: agent.WorkspaceID, ParentDelivery: string(agent.Delivery),
			WorkspaceEnforcement: string(agent.Enforcement), ResultAvailable: agent.ResultAvailable,
			Observation: optional(string(agent.Observation)),
		}
	}
	if context := t.Context; context.Presence == registry.Reported {
		result.Context = &wire.TaskRegistryContext{
			Epoch: envelope.Decimal(context.Epoch), Phase: string(context.Phase),
			Source: optional(string(context.Source)), Code: optional(text(context.Code)),
		}
	}
	return result
}

func tasks(all []owner.Task) []wire.TaskRegistryTask {
	result := make([]wire.TaskRegistryTask, len(all))
	for i, each := range all {
		result[i] = task(each)
	}
	return result
}

// state answers with the whole state, change with what one change left.
func state(s owner.State) (*envelope.Outcome, error) {
	return envelope.ShapedResult("TaskRegistryState", wire.TaskRegistryState{Revision: envelope.Decimal(s.Revision), Tasks: tasks(s.Tasks)}, nil)
}

func change(c owner.Change) (*envelope.Outcome, error) {
	result := wire.TaskRegistryChange{Revision: envelope.Decimal(c.Revision)}
	if c.Task != nil {
		changed := task(*c.Task)
		result.Task = &changed
	}
	return envelope.ShapedResult("TaskRegistryChange", result, nil)
}

func summary(agent wire.TaskRegistryAgent) *registry.AgentSummary {
	result := &registry.AgentSummary{
		Presence: registry.Reported, Phase: registry.AgentPhase(agent.Phase), WorkspaceID: agent.WorkspaceId,
		Delivery: registry.Delivery(agent.ParentDelivery), Enforcement: registry.Enforcement(agent.WorkspaceEnforcement),
		ResultAvailable: agent.ResultAvailable,
	}
	if agent.AssignmentBindingSha256 != nil {
		result.Binding = *agent.AssignmentBindingSha256
	}
	if agent.Observation != nil {
		result.Observation = registry.Observation(*agent.Observation)
	}
	return result
}

func continuity(context wire.TaskRegistryContext) *registry.ContextSummary {
	result := &registry.ContextSummary{
		Presence: registry.Reported, Epoch: envelope.Uint(context.Epoch), Phase: registry.ContextStage(context.Phase),
	}
	if context.Source != nil {
		result.Source = registry.Source(*context.Source)
	}
	if context.Code != nil {
		result.Code = *context.Code
	}
	return result
}
