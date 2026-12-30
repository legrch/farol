package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// CaptureCommand names already selected turns of one Chat turn and parent.
// Capacity is an immutable profile-wide bound, not a request-selected budget.
type CaptureCommand struct {
	Scope      []task.CurrentBinding
	ChatHandle string
	Parent     task.Parent
	Capacity   int
}

// CaptureWorkflow captures immutable associations. It never selects a Task turn,
// connects a provider, persists a plan, reserves capacity or restores admission.
// Only the concrete SAME Task filesystem can participate in global admission.
func CaptureWorkflow(ctx context.Context, s *Service, d WorkflowDependencies, c CaptureCommand) (*Workflow, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	if !s.d.Bound() || len(c.Scope) == 0 || len(c.Scope) > wf.MaxSteps || c.Capacity < 1 || c.Capacity > maxCapacity || s.d.Missing(d.Composer) || !task.ID(c.Parent.ThreadID) || !task.ID(c.Parent.TurnID) {
		return nil, wf.ErrWorkflowInvalid
	}
	chat, err := d.Chats(c.ChatHandle)
	if err != nil || chat.Conversation == nil {
		return nil, wf.ErrWorkflowIdentity
	}
	w := &Workflow{profile: s, d: d, parent: c.Parent, chat: chat, turns: make(map[string]captured, len(c.Scope))}
	store, ok := d.Stores()
	if !ok {
		return nil, wf.ErrWorkflowUnavailable
	}
	w.store = store
	if err := w.capture(c); err != nil {
		return nil, err
	}
	// No lifetime gate is held across actual parent, journal or provider IO.
	if err = w.Recheck(ctx, wf.Parent(c.Parent)); err != nil {
		return nil, err
	}
	w.runner, err = d.Runners(store, w, d.Composer, w, c.Capacity)
	if err != nil {
		return nil, err
	}
	if err = w.ready(ctx); err != nil {
		return nil, err
	}
	return w, nil
}

// capture keeps the original handles inside the workflow. Only the inert
// associations are examined under the gate.
func (w *Workflow) capture(c CaptureCommand) error {
	s := w.profile
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	if s.d.Closed.Load() {
		return wf.ErrWorkflowUnavailable
	}
	for _, scope := range c.Scope {
		record := s.tasks[scope.TaskID]
		if record == nil || w.turns[scope.TaskID].owner != nil || record.parent != c.Parent {
			return wf.ErrWorkflowIdentity
		}
		selected, ok := record.turns[scope]
		if !ok || selected.route == nil || selected.route.Selection() != scope || !w.d.Controls.Facade(selected.control) || selected.authority.parent == nil || selected.chatHandle != c.ChatHandle {
			return wf.ErrWorkflowIdentity
		}
		original := make(map[task.CurrentBinding]any, len(record.turns))
		for key, turn := range record.turns {
			// Earlier operation reads must use their exact retained epoch facade.
			// A later association is never adopted by this captured workflow.
			if w.d.Controls.Facade(turn.control) && turn.chatHandle == c.ChatHandle {
				original[key] = turn.control
			}
		}
		w.turns[scope.TaskID] = captured{owner: record.owner, scope: scope, selected: selected, original: original, binding: record.selection.Binding()}
		w.order = append(w.order, scope.TaskID)
	}
	return nil
}
