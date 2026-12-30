package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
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
	Composer   capability.WorkflowComposer
}

// CaptureWorkflow captures immutable associations. It never selects a Task turn,
// connects a provider, persists a plan, reserves capacity or restores admission.
// Only the concrete SAME Task filesystem can participate in global admission.
func CaptureWorkflow(ctx context.Context, s *Service, d WorkflowDependencies, c CaptureCommand) (*Workflow, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	if !s.d.Bound() || len(c.Scope) == 0 || len(c.Scope) > wf.MaxSteps || c.Capacity < 1 || c.Capacity > maxCapacity || s.d.Missing(c.Composer) || !task.ID(c.Parent.ThreadID) || !task.ID(c.Parent.TurnID) {
		return nil, wf.ErrWorkflowInvalid
	}
	chat, err := d.Chats(c.ChatHandle)
	if err != nil || chat.Conversation == nil {
		return nil, wf.ErrWorkflowIdentity
	}
	w := &Workflow{profile: s, d: d, parent: c.Parent, chat: chat, turns: make(map[string]captured, len(c.Scope))}
	// One copy, so every captured association belongs to the same instant.
	retained, err := s.Retained(ctx, RetainedQuery{Scopes: c.Scope, Siblings: true})
	if err != nil {
		return nil, wf.ErrWorkflowUnavailable
	}
	store, ok := d.Stores()
	if !ok || retained.Closed {
		return nil, wf.ErrWorkflowUnavailable
	}
	w.store = store
	for _, scope := range c.Scope {
		record := retained.Selected[scope.TaskID]
		if record == nil || w.turns[scope.TaskID].owner != nil || record.Parent != c.Parent {
			return nil, wf.ErrWorkflowIdentity
		}
		selected, ok := record.Turns[scope]
		if !ok || selected.Route == nil || selected.Route.Selection() != scope || !d.Controls.Facade(selected.Control) || selected.Parent == nil || selected.ChatHandle != c.ChatHandle {
			return nil, wf.ErrWorkflowIdentity
		}
		original := make(map[task.CurrentBinding]any, len(record.Turns))
		for key, turn := range record.Turns {
			// Earlier operation reads must use their exact retained epoch facade.
			// A later association is never adopted by this captured workflow.
			if d.Controls.Facade(turn.Control) && turn.ChatHandle == c.ChatHandle {
				original[key] = turn.Control
			}
		}
		w.turns[scope.TaskID] = captured{owner: record.Owner, scope: scope, selected: selected, original: original, binding: record.Binding}
		w.order = append(w.order, scope.TaskID)
		w.scopes = append(w.scopes, scope)
	}
	// No lifetime gate is held across actual parent, journal or provider IO.
	if err = w.Recheck(ctx, wf.Parent(c.Parent)); err != nil {
		return nil, err
	}
	w.runner, err = d.Runners(store, w, c.Composer, w, c.Capacity)
	if err != nil {
		return nil, err
	}
	if err = w.ready(ctx); err != nil {
		return nil, err
	}
	return w, nil
}
