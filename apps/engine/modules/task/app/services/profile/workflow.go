package profile

import (
	"context"

	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// maxCapacity bounds the profile-wide capacity a workflow may be captured with.
const maxCapacity = 1024

// WorkflowDependencies are what a captured workflow reaches beyond its lifetime.
type WorkflowDependencies struct {
	Composer capability.WorkflowComposer
	Chats    peerport.WorkflowChats
	Stores   repo.WorkflowStores
	Controls capability.WorkflowControls
	Runners  capability.WorkflowRunners
}

// Workflow runs finite plans over ALREADY selected Task turns. It borrows the
// lifetime's journal, controls and initiating Chat turn, grants no selection,
// account, provider or storage authority, and owns no engine, client, scheduler
// or close operation.
type Workflow struct {
	profile *Service
	d       WorkflowDependencies
	store   repo.WorkflowStore
	runner  capability.WorkflowRunner
	parent  task.Parent
	chat    peerport.WorkflowChat
	turns   map[string]captured
	order   []string
}

// captured is one Task's association at the instant of capture.
type captured struct {
	owner    repo.ProfileOwner
	scope    task.CurrentBinding
	selected turn
	original map[task.CurrentBinding]any
	binding  task.Binding
}

// ready refuses a workflow whose lifetime, Chat turn, store or captured
// associations are no longer the originals. It compares handles by identity.
func (w *Workflow) ready(ctx context.Context) error {
	if w == nil || w.profile == nil || w.store == nil || len(w.turns) == 0 {
		return wf.ErrWorkflowUnavailable
	}
	if err := w.profile.available(ctx); err != nil {
		return err
	}
	chat, err := w.d.Chats(w.chat.ID)
	if err != nil || chat.Conversation != w.chat.Conversation || chat.Binding != w.chat.Binding {
		return wf.ErrWorkflowIdentity
	}
	current, ok := w.d.Stores()
	if !ok || current != w.store {
		return wf.ErrWorkflowIdentity
	}
	w.profile.d.Gate.Lock()
	defer w.profile.d.Gate.Unlock()
	for id, held := range w.turns {
		record := w.profile.tasks[id]
		if record == nil || record.owner != held.owner || record.parent != w.parent || record.selection.Binding() != held.binding {
			return wf.ErrWorkflowIdentity
		}
		t, ok := record.turns[held.scope]
		if !ok || t.control != held.selected.control || t.route != held.selected.route || t.authority.parent != held.selected.authority.parent || t.chatHandle != w.chat.ID {
			return wf.ErrWorkflowIdentity
		}
	}
	return w.profile.available(ctx)
}

// stored checks that the retained plan of an ID belongs to this workflow.
func (w *Workflow) stored(ctx context.Context, id string) error {
	if err := w.ready(ctx); err != nil {
		return err
	}
	plan, err := w.store.Plan(ctx, id)
	if err != nil {
		return err
	}
	if _, err = w.admit(plan); err != nil {
		return err
	}
	return w.ready(ctx)
}

// Joined is the store the workflow captured. No production code calls it; tests,
// composition's included, are the only readers.
func (w *Workflow) Joined() repo.WorkflowStore { return w.store }

// Recheck reads every captured turn's own parent. The retained parent peers
// already own their original Chat facade and binding; IDs or a newly looked-up
// parent are never substitutes.
func (w *Workflow) Recheck(ctx context.Context, requested wf.Parent) error {
	if err := w.ready(ctx); err != nil {
		return err
	}
	if requested != wf.Parent(w.parent) {
		return wf.ErrWorkflowIdentity
	}
	seen := make(map[peerport.ProfileParent]bool)
	for _, id := range w.order {
		peer := w.turns[id].selected.authority.parent
		if !seen[peer] {
			if err := peer.RecheckParent(ctx, task.Parent(requested)); err != nil {
				return err
			}
			seen[peer] = true
		}
	}
	return w.ready(ctx)
}

// Selected is the captured current control of a Task.
func (w *Workflow) Selected(ctx context.Context, id string) (any, error) {
	if err := w.ready(ctx); err != nil {
		return nil, err
	}
	held, ok := w.turns[id]
	if !ok {
		return nil, wf.ErrWorkflowIdentity
	}
	return held.selected.control, nil
}

// Original is the control of the turn that issued an operation, for reading it.
func (w *Workflow) Original(ctx context.Context, id, operation string) (any, error) {
	if err := w.ready(ctx); err != nil {
		return nil, err
	}
	held, ok := w.turns[id]
	if !ok {
		return nil, wf.ErrWorkflowIdentity
	}
	op, err := w.store.Lookup(ctx, operation)
	if err != nil {
		return nil, wf.ErrWorkflowUnknown
	}
	if err = w.ready(ctx); err != nil {
		return nil, err
	}
	if op == nil {
		// Only the original facade's TASK_NOT_FOUND read can prove absence.
		return held.selected.control, nil
	}
	intent := op.Intent
	if intent.TaskID != id || intent.Binding != held.binding || intent.Parent != w.parent {
		return nil, wf.ErrWorkflowIdentity
	}
	a := intent.Admission
	scope := task.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}
	control, ok := held.original[scope]
	if !ok {
		return nil, wf.ErrWorkflowIdentity
	}
	return control, nil
}

// Resolve answers a selection from the captured turn that matches it. Matching
// Tasks with different bindings are ambiguous; with one binding the last capture
// answers.
func (w *Workflow) Resolve(ctx context.Context, in capability.WorkflowSelection) (any, error) {
	if err := w.ready(ctx); err != nil {
		return nil, err
	}
	var match *captured
	for _, id := range w.order {
		value := w.turns[id]
		b := value.binding
		if string(b.Provider) == in.Provider && b.ProjectID == in.ProjectID && b.WorkspaceID == in.WorkspaceID && b.ModelAlias == in.ModelAlias && b.Effort == in.Effort {
			if match != nil && match.binding != value.binding {
				return nil, wf.ErrWorkflowIdentity
			}
			match = &value
		}
	}
	if match == nil {
		return nil, wf.ErrWorkflowIdentity
	}
	binding, answer, err := w.d.Controls.Resolve(ctx, match.selected.control, in)
	if err != nil {
		return nil, err
	}
	if binding == nil || *binding != match.binding {
		return nil, wf.ErrWorkflowIdentity
	}
	if err = w.ready(ctx); err != nil {
		return nil, err
	}
	return answer, nil
}

var (
	_ capability.WorkflowRoutes  = (*Workflow)(nil)
	_ capability.WorkflowParents = (*Workflow)(nil)
)

// admit takes the workflow's own copy of a plan over captured Tasks only.
func (w *Workflow) admit(plan wf.Plan) (wf.Plan, error) {
	copied, err := wf.Capture(plan)
	if err != nil {
		return wf.Plan{}, wf.ErrWorkflowInvalid
	}
	if copied.Parent != wf.Parent(w.parent) {
		return wf.Plan{}, wf.ErrWorkflowIdentity
	}
	for _, step := range copied.Steps {
		if w.turns[step.TaskID].owner == nil {
			return wf.Plan{}, wf.ErrWorkflowIdentity
		}
	}
	return copied, nil
}
