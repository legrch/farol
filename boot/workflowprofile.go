package boot

import (
	"context"

	turndesktop "github.com/legrch/farol/modules/chat/desktop/turn"
	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/app/services/profile"
	workflow "github.com/legrch/farol/modules/task/app/services/workflow"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/domain/task"
	wf "github.com/legrch/farol/modules/task/domain/workflow"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
	workflowrt "github.com/legrch/farol/modules/task/infra/workflow"
)

// WorkflowProfileInput is trusted Root composition over ALREADY selected Task
// turns. It grants no selection, account, provider or native storage authority.
// Capacity is an immutable profile-wide bound, not a request-selected budget.
type WorkflowProfileInput struct {
	Scope      []port.CurrentBinding
	ChatHandle string
	Parent     controlct.Parent
	Capacity   int
	Composer   port.WorkflowComposer
}

// WorkflowProfile borrows the original Task profile's journal, controls and
// initiating Chat handle. It owns no engine, client, scheduler or close operation.
// NativeRuntime does not expose or automatically activate this facade.
type WorkflowProfile struct {
	profile *TaskProfile
	store   *taskrepo.Filesystem
	runtime *workflowrt.Runtime
	parent  controlct.Parent
	handle  turndesktop.Handle
	turns   map[string]workflowProfileTask
	order   []string
	scopes  []port.CurrentBinding
}

type workflowProfileTask struct {
	owner    port.ProfileOwner
	scope    port.CurrentBinding
	selected profile.RetainedTurn
	control  *controlct.Contract
	original map[port.CurrentBinding]*controlct.Contract
	binding  task.Binding
}

// NewWorkflow captures immutable associations. It never selects a Task turn,
// connects a provider, persists a plan, reserves capacity or restores admission.
// Only the concrete SAME Task Filesystem can participate in global admission.
func (p *TaskProfile) NewWorkflow(ctx context.Context, in WorkflowProfileInput) (*WorkflowProfile, error) {
	if err := p.Available(ctx); err != nil {
		return nil, err
	}
	if !taskProfileIdentity(p.peer, p.owner, p.chat) || len(in.Scope) == 0 || len(in.Scope) > wf.MaxSteps || in.Capacity < 1 || in.Capacity > 1024 || taskRuntimeMissing(in.Composer) || !task.ID(in.Parent.ThreadID) || !task.ID(in.Parent.TurnID) {
		return nil, port.ErrWorkflowInvalid
	}
	handle, err := p.chat.Get(in.ChatHandle)
	if err != nil || handle.Conversation == nil {
		return nil, port.ErrWorkflowIdentity
	}
	w := &WorkflowProfile{profile: p, parent: in.Parent, handle: handle, turns: make(map[string]workflowProfileTask, len(in.Scope))}
	// One copy, so every captured association belongs to the same instant.
	retained, err := p.lifetime.Retained(ctx, profile.RetainedQuery{Scopes: in.Scope, Siblings: true})
	if err != nil {
		return nil, port.ErrWorkflowUnavailable
	}
	store, ok := p.journal.Journal.(*taskrepo.Filesystem)
	if !ok || store == nil || retained.Closed {
		return nil, port.ErrWorkflowUnavailable
	}
	w.store = store
	for _, scope := range in.Scope {
		record := retained.Selected[scope.TaskID]
		if record == nil || w.turns[scope.TaskID].owner != nil || record.Parent != task.Parent(in.Parent) {
			return nil, port.ErrWorkflowIdentity
		}
		selected, ok := record.Turns[scope]
		control, _ := selected.Control.(*controlct.Contract)
		if !ok || selected.Route == nil || selected.Route.Selection() != scope || control == nil || selected.Parent == nil || selected.ChatHandle != in.ChatHandle {
			return nil, port.ErrWorkflowIdentity
		}
		original := make(map[port.CurrentBinding]*controlct.Contract, len(record.Turns))
		for key, turn := range record.Turns {
			// Earlier operation reads must use their exact retained epoch facade.
			// A later association is never adopted by this captured profile.
			if earlier, _ := turn.Control.(*controlct.Contract); earlier != nil && turn.ChatHandle == in.ChatHandle {
				original[key] = earlier
			}
		}
		w.turns[scope.TaskID] = workflowProfileTask{record.Owner, scope, selected, control, original, record.Binding}
		w.order = append(w.order, scope.TaskID)
		w.scopes = append(w.scopes, scope)
	}
	// No profile mutex is held across actual parent, journal or provider IO.
	parent := workflowProfileParent{workflow: w}
	if err = parent.Recheck(ctx, wf.Parent(in.Parent)); err != nil {
		return nil, err
	}
	tasks, err := workflowrt.NewTasks(workflowProfileRoutes{workflow: w})
	if err != nil {
		return nil, err
	}
	w.runtime, err = workflowrt.New(store, tasks, in.Composer, workflow.NewEngine, parent, in.Capacity)
	if err != nil {
		return nil, err
	}
	if err = w.ready(ctx); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *WorkflowProfile) ready(ctx context.Context) error {
	if w == nil || w.profile == nil || w.store == nil || len(w.turns) == 0 {
		return port.ErrWorkflowUnavailable
	}
	if err := w.profile.Available(ctx); err != nil {
		return err
	}
	h, err := w.profile.chat.Get(w.handle.ID)
	if err != nil || h.Conversation != w.handle.Conversation || h.Binding != w.handle.Binding {
		return port.ErrWorkflowIdentity
	}
	p := w.profile
	// The captured turns only: ready runs around every workflow step.
	retained, _ := p.lifetime.Retained(context.Background(), profile.RetainedQuery{Scopes: w.scopes})
	actual, ok := p.journal.Journal.(*taskrepo.Filesystem)
	valid := ok && actual == w.store && !retained.Closed
	for id, captured := range w.turns {
		record := retained.Selected[id]
		if record == nil || record.Owner != captured.owner || record.Parent != task.Parent(w.parent) || record.Binding != captured.binding {
			valid = false
			break
		}
		turn, ok := record.Turns[captured.scope]
		if !ok || turn.Control != captured.selected.Control || turn.Route != captured.selected.Route || turn.Parent != captured.selected.Parent || turn.ChatHandle != w.handle.ID {
			valid = false
			break
		}
	}
	if !valid {
		return port.ErrWorkflowIdentity
	}
	return p.Available(ctx)
}

func (w *WorkflowProfile) capture(plan wf.Plan) (wf.Plan, error) {
	captured, err := wf.Capture(plan)
	if err != nil {
		return wf.Plan{}, port.ErrWorkflowInvalid
	}
	if captured.Parent != wf.Parent(w.parent) {
		return wf.Plan{}, port.ErrWorkflowIdentity
	}
	for _, step := range captured.Steps {
		if w.turns[step.TaskID].owner == nil {
			return wf.Plan{}, port.ErrWorkflowIdentity
		}
	}
	return captured, nil
}

func (w *WorkflowProfile) Activate(ctx context.Context, plan wf.Plan, budget wf.Budget) (port.WorkflowReport, error) {
	if err := w.ready(ctx); err != nil {
		return port.WorkflowReport{}, err
	}
	captured, err := w.capture(plan)
	if err != nil {
		return port.WorkflowReport{}, err
	}
	out, err := w.runtime.Activate(ctx, captured, budget)
	if closed := w.ready(ctx); closed != nil {
		return port.WorkflowReport{}, closed
	}
	return out, err
}

func (w *WorkflowProfile) retained(ctx context.Context, id string) error {
	if err := w.ready(ctx); err != nil {
		return err
	}
	plan, err := w.store.ReadWorkflow(ctx, id)
	if err != nil {
		return err
	}
	if _, err = w.capture(plan.Plan); err != nil {
		return err
	}
	return w.ready(ctx)
}

// Reconnect is observation only; stored plans and captured positive receipts
// cannot restore a Task/Chat admission or issue another callback after restart.
func (w *WorkflowProfile) Reconnect(ctx context.Context, id string, budget wf.Budget) (port.WorkflowReport, error) {
	if err := w.retained(ctx, id); err != nil {
		return port.WorkflowReport{}, err
	}
	out, err := w.runtime.Reconnect(ctx, id, budget)
	if closed := w.ready(ctx); closed != nil {
		return port.WorkflowReport{}, closed
	}
	return out, err
}
func (w *WorkflowProfile) Cancel(ctx context.Context, id string) (port.WorkflowReport, error) {
	if err := w.retained(ctx, id); err != nil {
		return port.WorkflowReport{}, err
	}
	out, err := w.runtime.Cancel(ctx, id)
	if closed := w.ready(ctx); closed != nil {
		return port.WorkflowReport{}, closed
	}
	return out, err
}
func (w *WorkflowProfile) Deliver(ctx context.Context, id string) (port.WorkflowReport, error) {
	if err := w.retained(ctx, id); err != nil {
		return port.WorkflowReport{}, err
	}
	out, err := w.runtime.Deliver(ctx, id)
	if closed := w.ready(ctx); closed != nil {
		return port.WorkflowReport{}, closed
	}
	return out, err
}

type workflowProfileParent struct{ workflow *WorkflowProfile }

func (a workflowProfileParent) Recheck(ctx context.Context, requested wf.Parent) error {
	w := a.workflow
	if err := w.ready(ctx); err != nil {
		return err
	}
	if requested != wf.Parent(w.parent) {
		return port.ErrWorkflowIdentity
	}
	// The actual retained parent peers already own their original Chat current
	// facade and binding. IDs or a newly looked-up parent are never substitutes.
	seen := make(map[port.ProfileParent]bool)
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

type workflowProfileRoutes struct{ workflow *WorkflowProfile }

func (r workflowProfileRoutes) Selected(ctx context.Context, id string) (*controlct.Contract, error) {
	if err := r.workflow.ready(ctx); err != nil {
		return nil, err
	}
	captured, ok := r.workflow.turns[id]
	if !ok || captured.control == nil {
		return nil, port.ErrWorkflowIdentity
	}
	return captured.control, nil
}
func (r workflowProfileRoutes) Original(ctx context.Context, id, operation string) (*controlct.Contract, error) {
	if err := r.workflow.ready(ctx); err != nil {
		return nil, err
	}
	captured, ok := r.workflow.turns[id]
	if !ok {
		return nil, port.ErrWorkflowIdentity
	}
	op, err := r.workflow.store.Lookup(ctx, operation)
	if err != nil {
		return nil, port.ErrWorkflowUnknown
	}
	if err = r.workflow.ready(ctx); err != nil {
		return nil, err
	}
	if op == nil {
		// Only the original facade's TASK_NOT_FOUND read can prove absence.
		return captured.control, nil
	}
	intent := op.Intent
	if intent.TaskID != id || intent.Binding != captured.binding || intent.Parent != task.Parent(r.workflow.parent) {
		return nil, port.ErrWorkflowIdentity
	}
	a := intent.Admission
	scope := port.CurrentBinding{OwnerID: a.OwnerID, SessionID: a.SessionID, TaskID: a.TaskID, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantID, TurnID: a.TurnID}
	control, ok := captured.original[scope]
	if !ok {
		return nil, port.ErrWorkflowIdentity
	}
	return control, nil
}

func workflowProfileBinding(b task.Binding) controlct.Binding {
	root := func(in task.Root) controlct.Root {
		return controlct.Root{Path: in.Path, Device: in.Device, Inode: in.Inode, GitCommonDirectory: in.GitCommonDirectory}
	}
	return controlct.Binding{Provider: controlct.Provider(b.Provider), ProfileID: b.ProfileID, HostID: b.HostID, ProjectID: b.ProjectID, WorkspaceID: b.WorkspaceID, Project: root(b.Project), Writer: root(b.Writer), ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest}
}
func (r workflowProfileRoutes) Resolve(ctx context.Context, in port.WorkflowSelection) (*controlct.ResolveResponse, error) {
	if err := r.workflow.ready(ctx); err != nil {
		return nil, err
	}
	var captured *workflowProfileTask
	for _, id := range r.workflow.order {
		value := r.workflow.turns[id]
		b := value.binding
		if string(b.Provider) == in.Provider && b.ProjectID == in.ProjectID && b.WorkspaceID == in.WorkspaceID && b.ModelAlias == in.ModelAlias && b.Effort == in.Effort {
			if captured != nil && captured.binding != value.binding {
				return nil, port.ErrWorkflowIdentity
			}
			copy := value
			captured = &copy
		}
	}
	if captured == nil {
		return nil, port.ErrWorkflowIdentity
	}
	out, err := captured.control.Resolve(ctx, controlct.ResolveRequest{Selection: controlct.Selection{Provider: controlct.Provider(in.Provider), ProjectID: in.ProjectID, WorkspaceID: in.WorkspaceID, ModelAlias: in.ModelAlias, Effort: in.Effort}})
	if err != nil {
		return nil, err
	}
	if out == nil || out.Binding != workflowProfileBinding(captured.binding) {
		return nil, port.ErrWorkflowIdentity
	}
	if err = r.workflow.ready(ctx); err != nil {
		return nil, err
	}
	return out, nil
}
