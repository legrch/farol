package registry

import (
	"strings"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// stated is a method on the wire that answers the whole state.
func stated[Body any](request string) invocation.Call[Body, *taskv1.RegistryState] {
	return invocation.Call[Body, *taskv1.RegistryState]{
		Request: request, Response: "TaskRegistryState", Ended: ended[Body],
		Result: func(out *taskv1.RegistryState) (any, error) {
			tasks := make([]wire.TaskRegistryTask, len(out.GetTasks()))
			for i, each := range out.GetTasks() {
				tasks[i] = shown(each)
			}
			return wire.TaskRegistryState{Revision: envelope.Decimal(out.GetRevision()), Tasks: tasks}, nil
		},
	}
}

// altered is a method on the wire that answers what one change left.
func altered[Body any](request string) invocation.Call[Body, *taskv1.RegistryChange] {
	return invocation.Call[Body, *taskv1.RegistryChange]{
		Request: request, Response: "TaskRegistryChange", Ended: ended[Body],
		Result: func(out *taskv1.RegistryChange) (any, error) {
			answer := wire.TaskRegistryChange{Revision: envelope.Decimal(out.GetRevision())}
			if each := out.GetTask(); each != nil {
				changed := shown(each)
				answer.Task = &changed
			}
			return answer, nil
		},
	}
}

// shown is a task as the wire spells it.
func shown(t *taskv1.RegistryTask) wire.TaskRegistryTask {
	result := wire.TaskRegistryTask{
		TaskId: t.GetTaskId(), SessionId: t.GetSessionId(), TurnId: t.GetTurnId(), Label: t.GetLabel(),
		RequestedModel: t.RequestedModel, ObservedModel: t.ObservedModel,
		RequestedMode: t.RequestedMode, ObservedMode: t.ObservedMode,
		HasComputer: t.GetHasComputer(), Pinned: t.GetPinned(), Lifecycle: t.GetLifecycle(),
		ConversationUrl: t.ConversationUrl,
	}
	if agent := t.GetAgent(); agent != nil {
		result.Agent = &wire.TaskRegistryAgent{
			AssignmentBindingSha256: agent.AssignmentBindingSha256, Phase: agent.GetPhase(),
			WorkspaceId: agent.GetWorkspaceId(), ParentDelivery: agent.GetParentDelivery(),
			WorkspaceEnforcement: agent.GetWorkspaceEnforcement(), ResultAvailable: agent.GetResultAvailable(),
			Observation: agent.Observation,
		}
	}
	if context := t.GetContext(); context != nil {
		result.Context = &wire.TaskRegistryContext{
			Epoch: envelope.Decimal(context.GetEpoch()), Phase: context.GetPhase(),
			Source: context.Source, Code: context.Code,
		}
	}
	return result
}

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

func task(t owner.Task) *taskv1.RegistryTask {
	result := &taskv1.RegistryTask{
		TaskId: t.ID, SessionId: t.SessionID, TurnId: t.TurnID, Label: text(t.Label),
		RequestedModel: optional(text(t.RequestedModel)), ObservedModel: optional(text(t.ObservedModel)),
		RequestedMode: optional(text(t.RequestedMode)), ObservedMode: optional(text(t.ObservedMode)),
		HasComputer: t.HasComputer, Pinned: t.Pinned, Lifecycle: string(t.Lifecycle),
		ConversationUrl: optional(t.ConversationURL),
	}
	if agent := t.Agent; agent.Presence == registry.Reported {
		result.Agent = &taskv1.RegistryAgent{
			AssignmentBindingSha256: optional(agent.Binding), Phase: string(agent.Phase),
			WorkspaceId: agent.WorkspaceID, ParentDelivery: string(agent.Delivery),
			WorkspaceEnforcement: string(agent.Enforcement), ResultAvailable: agent.ResultAvailable,
			Observation: optional(string(agent.Observation)),
		}
	}
	if context := t.Context; context.Presence == registry.Reported {
		result.Context = &taskv1.RegistryContext{
			Epoch: context.Epoch, Phase: string(context.Phase),
			Source: optional(string(context.Source)), Code: optional(text(context.Code)),
		}
	}
	return result
}

// state answers with the whole state, change with what one change left.
func state(s owner.State) *taskv1.RegistryState {
	result := &taskv1.RegistryState{Revision: s.Revision, Tasks: make([]*taskv1.RegistryTask, len(s.Tasks))}
	for i, each := range s.Tasks {
		result.Tasks[i] = task(each)
	}
	return result
}

func change(c owner.Change) *taskv1.RegistryChange {
	result := &taskv1.RegistryChange{Revision: c.Revision}
	if c.Task != nil {
		result.Task = task(*c.Task)
	}
	return result
}
