package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// maxCapacity bounds the profile-wide capacity a workflow may be captured with.
const maxCapacity = 1024

// WorkflowDependencies are what a captured workflow reaches beyond its lifetime.
type WorkflowDependencies struct {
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
	scopes  []task.CurrentBinding
}

// captured is one Task's association at the instant of capture.
type captured struct {
	owner    repo.ProfileOwner
	scope    task.CurrentBinding
	selected RetainedTurn
	original map[task.CurrentBinding]any
	binding  task.Binding
}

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
	// The captured turns only: ready runs around every workflow step.
	retained, _ := w.profile.Retained(context.Background(), RetainedQuery{Scopes: w.scopes})
	current, ok := w.d.Stores()
	valid := ok && current == w.store && !retained.Closed
	for id, held := range w.turns {
		record := retained.Selected[id]
		if record == nil || record.Owner != held.owner || record.Parent != w.parent || record.Binding != held.binding {
			valid = false
			break
		}
		turn, ok := record.Turns[held.scope]
		if !ok || turn.Control != held.selected.Control || turn.Route != held.selected.Route || turn.Parent != held.selected.Parent || turn.ChatHandle != w.chat.ID {
			valid = false
			break
		}
	}
	if !valid {
		return wf.ErrWorkflowIdentity
	}
	return w.profile.available(ctx)
}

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

type ActivateCommand struct {
	Plan   wf.Plan
	Budget wf.Budget
}

type ActivateResult struct{ Report capability.WorkflowReport }

// Activate runs one round over a plan of captured Tasks. A withdrawal during the
// round is reported instead of the round's own answer.
func (w *Workflow) Activate(ctx context.Context, c ActivateCommand) (*ActivateResult, error) {
	if err := w.ready(ctx); err != nil {
		return nil, err
	}
	plan, err := w.admit(c.Plan)
	if err != nil {
		return nil, err
	}
	report, err := w.runner.Activate(ctx, plan, c.Budget)
	if closed := w.ready(ctx); closed != nil {
		return nil, closed
	}
	return &ActivateResult{Report: report}, err
}

type ReconnectCommand struct {
	WorkflowID string
	Budget     wf.Budget
}

type ReconnectResult struct{ Report capability.WorkflowReport }

// Reconnect is observation only; stored plans and captured positive receipts
// cannot restore a Task/Chat admission or issue another callback after restart.
func (w *Workflow) Reconnect(ctx context.Context, c ReconnectCommand) (*ReconnectResult, error) {
	if err := w.stored(ctx, c.WorkflowID); err != nil {
		return nil, err
	}
	report, err := w.runner.Reconnect(ctx, c.WorkflowID, c.Budget)
	if closed := w.ready(ctx); closed != nil {
		return nil, closed
	}
	return &ReconnectResult{Report: report}, err
}

type CancelCommand struct{ WorkflowID string }

type CancelResult struct{ Report capability.WorkflowReport }

func (w *Workflow) Cancel(ctx context.Context, c CancelCommand) (*CancelResult, error) {
	if err := w.stored(ctx, c.WorkflowID); err != nil {
		return nil, err
	}
	report, err := w.runner.Cancel(ctx, c.WorkflowID)
	if closed := w.ready(ctx); closed != nil {
		return nil, closed
	}
	return &CancelResult{Report: report}, err
}

type DeliverCommand struct{ WorkflowID string }

type DeliverResult struct{ Report capability.WorkflowReport }

func (w *Workflow) Deliver(ctx context.Context, c DeliverCommand) (*DeliverResult, error) {
	if err := w.stored(ctx, c.WorkflowID); err != nil {
		return nil, err
	}
	report, err := w.runner.Deliver(ctx, c.WorkflowID)
	if closed := w.ready(ctx); closed != nil {
		return nil, closed
	}
	return &DeliverResult{Report: report}, err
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
		peer := w.turns[id].selected.Parent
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
	return held.selected.Control, nil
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
		return held.selected.Control, nil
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
	binding, answer, err := w.d.Controls.Resolve(ctx, match.selected.Control, in)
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
