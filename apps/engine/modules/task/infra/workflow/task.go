// Package workflow adapts finite workflows to the existing Task owner.
// It creates no provider, authority, journal, timer, or Task owner.
package workflow

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
)

// Routes is supplied by trusted composition on the SAME selected TaskProfile.
// Original selects the retained operation's original epoch for read-only access;
// Selected supplies the already approved current mutation/observation route.
// Resolve reads the existing selected host/model authority, never a catalogue guess.
// Implementations must not manufacture an Owner, admission epoch, or provider.
type Routes interface {
	Original(context.Context, string, string) (*control.Contract, error)
	Selected(context.Context, string) (*control.Contract, error)
	Resolve(context.Context, capability.WorkflowSelection) (*control.ResolveResponse, error)
}

type Tasks struct{ routes Routes }

var _ capability.WorkflowTasks = (*Tasks)(nil)

func NewTasks(routes Routes) (*Tasks, error) {
	if routes == nil {
		return nil, wf.ErrWorkflowUnavailable
	}
	return &Tasks{routes: routes}, nil
}

func validContext(ctx context.Context) error {
	if ctx == nil {
		return wf.ErrWorkflowInvalid
	}
	return ctx.Err()
}
func (t *Tasks) selected(ctx context.Context, id string) (*control.Contract, error) {
	if err := validContext(ctx); err != nil {
		return nil, err
	}
	if t == nil || t.routes == nil {
		return nil, wf.ErrWorkflowUnavailable
	}
	if !wf.ID(id) {
		return nil, wf.ErrWorkflowInvalid
	}
	c, err := t.routes.Selected(ctx, id)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, wf.ErrWorkflowUnavailable
	}
	return c, nil
}
func lifecycle(state control.Lifecycle) wf.State {
	switch state {
	case control.Running:
		return wf.Running
	case control.Completed:
		return wf.Completed
	case control.Failed:
		return wf.Failed
	case control.Interrupted:
		return wf.Cancelled
	case control.NeedsInput:
		return wf.NeedsInput
	default:
		return wf.Unknown
	}
}
func record(taskID, operationID string, action control.Action, receipt control.Receipt) (capability.WorkflowRecord, error) {
	if !wf.ID(taskID) || !wf.ID(operationID) || (action != control.Create && action != control.Continue && action != control.Resume && action != control.Message && action != control.Cancel && action != control.Deliver) ||
		(receipt.State != control.Known && receipt.State != control.Uncertain && receipt.State != control.Rejected) {
		return capability.WorkflowRecord{}, wf.ErrWorkflowUnknown
	}
	return capability.WorkflowRecord{Found: true, TaskID: taskID, OperationID: operationID, Action: string(action), State: capability.WorkflowReceiptState(receipt.State), Outcome: lifecycle(receipt.Lifecycle), Reference: capability.WorkflowReference(receipt.Reference), Output: receipt.Result, CancelRequested: receipt.CancelRequested}, nil
}
func mutation(out *control.MutationResponse, err error, taskID, operationID string, action control.Action) (capability.WorkflowRecord, error) {
	var failure *control.Failure
	if errors.As(err, &failure) && failure.Code == "TASK_PROJECT_BUSY" {
		return capability.WorkflowRecord{}, task.ErrBusy
	}
	if err != nil {
		return capability.WorkflowRecord{}, err
	}
	if out == nil || out.TaskID != taskID || out.OperationID != operationID {
		return capability.WorkflowRecord{}, wf.ErrWorkflowIdentity
	}
	return record(out.TaskID, out.OperationID, action, out.Receipt)
}
func selection(in capability.WorkflowSelection) control.Selection {
	return control.Selection{Provider: control.Provider(in.Provider), ProjectID: in.ProjectID, WorkspaceID: in.WorkspaceID, ModelAlias: in.ModelAlias, Effort: in.Effort}
}

// Only a classified successful missing-operation query proves absence. Missing
// routes, lost ACKs and identity errors never become another launch opportunity.
func (t *Tasks) Read(ctx context.Context, taskID, operationID string) (capability.WorkflowRecord, error) {
	if err := validContext(ctx); err != nil {
		return capability.WorkflowRecord{}, err
	}
	if t == nil || t.routes == nil {
		return capability.WorkflowRecord{}, wf.ErrWorkflowUnavailable
	}
	if !wf.ID(taskID) || !wf.ID(operationID) {
		return capability.WorkflowRecord{}, wf.ErrWorkflowInvalid
	}
	c, err := t.routes.Original(ctx, taskID, operationID)
	if err != nil {
		return capability.WorkflowRecord{}, err
	}
	if c == nil {
		return capability.WorkflowRecord{}, wf.ErrWorkflowUnavailable
	}
	out, err := c.Operation(ctx, control.OperationRequest{OperationID: operationID})
	var failure *control.Failure
	if errors.As(err, &failure) && failure.Code == "TASK_NOT_FOUND" {
		return capability.WorkflowRecord{}, nil
	}
	if err != nil {
		return capability.WorkflowRecord{}, err
	}
	if out == nil || out.TaskID != taskID || out.OperationID != operationID {
		return capability.WorkflowRecord{}, wf.ErrWorkflowIdentity
	}
	return record(out.TaskID, out.OperationID, out.Action, out.Receipt)
}
func (t *Tasks) Resolve(ctx context.Context, in capability.WorkflowSelection) (map[wf.Capability]bool, error) {
	if err := validContext(ctx); err != nil {
		return nil, err
	}
	if t == nil || t.routes == nil {
		return nil, wf.ErrWorkflowUnavailable
	}
	if in.Provider != string(control.Codex) && in.Provider != string(control.Claude) {
		return nil, wf.ErrWorkflowInvalid
	}
	out, err := t.routes.Resolve(ctx, in)
	if err != nil {
		return nil, err
	}
	if out == nil || out.Binding.Provider != control.Provider(in.Provider) || out.Binding.ProjectID != in.ProjectID || out.Binding.WorkspaceID != in.WorkspaceID || out.Binding.ModelAlias != in.ModelAlias || out.Binding.Effort != in.Effort {
		return nil, wf.ErrWorkflowIdentity
	}
	c := out.Capabilities
	return map[wf.Capability]bool{wf.CapabilityCreate: c.Create, wf.CapabilityCancel: c.Cancel, wf.CapabilityContinue: c.Continue, wf.CapabilityResume: c.Resume, wf.CapabilityMessage: c.Message}, nil
}
func (t *Tasks) Create(ctx context.Context, q capability.WorkflowLaunch) (capability.WorkflowRecord, error) {
	c, err := t.selected(ctx, q.TaskID)
	if err != nil {
		return capability.WorkflowRecord{}, err
	}
	out, err := c.Create(ctx, control.CreateRequest{OperationID: q.OperationID, TaskID: q.TaskID, Message: q.Message, Selection: selection(q.Selection), Parent: control.Parent(q.Parent)})
	return mutation(out, err, q.TaskID, q.OperationID, control.Create)
}
func (t *Tasks) Observe(ctx context.Context, taskID string) (capability.WorkflowResult, error) {
	c, err := t.selected(ctx, taskID)
	if err != nil {
		return capability.WorkflowResult{}, err
	}
	out, err := c.Result(ctx, control.TaskRequest{TaskID: taskID})
	if err != nil {
		return capability.WorkflowResult{}, err
	}
	if out == nil || out.TaskID != taskID || !wf.ID(out.DispatchID) {
		return capability.WorkflowResult{}, wf.ErrWorkflowIdentity
	}
	return capability.WorkflowResult{TaskID: out.TaskID, DispatchID: out.DispatchID, Reference: capability.WorkflowReference(out.Reference), Outcome: lifecycle(out.Lifecycle), Output: out.Text, Retained: out.Retained}, nil
}
func (t *Tasks) Cancel(ctx context.Context, q capability.WorkflowTarget) (capability.WorkflowRecord, error) {
	c, err := t.selected(ctx, q.TaskID)
	if err != nil {
		return capability.WorkflowRecord{}, err
	}
	out, err := c.CancelExact(ctx, control.CancelExactRequest{OperationID: q.OperationID, TaskID: q.TaskID, ExpectedDispatchID: q.ExpectedDispatchID, ExpectedReference: control.Reference(q.Reference)})
	return mutation(out, err, q.TaskID, q.OperationID, control.Cancel)
}
func (t *Tasks) Deliver(ctx context.Context, q capability.WorkflowTarget) (capability.WorkflowRecord, error) {
	c, err := t.selected(ctx, q.TaskID)
	if err != nil {
		return capability.WorkflowRecord{}, err
	}
	out, err := c.DeliverExact(ctx, control.DeliverExactRequest{OperationID: q.OperationID, TaskID: q.TaskID, ExpectedDispatchID: q.ExpectedDispatchID, ExpectedReference: control.Reference(q.Reference)})
	return mutation(out, err, q.TaskID, q.OperationID, control.Deliver)
}
func (t *Tasks) Followup(ctx context.Context, q capability.WorkflowFollowup) (capability.WorkflowRecord, error) {
	c, err := t.selected(ctx, q.TaskID)
	if err != nil {
		return capability.WorkflowRecord{}, err
	}
	var out *control.MutationResponse
	action := control.Continue
	if q.Resume {
		action = control.Resume
		out, err = c.ResumeExact(ctx, control.ResumeExactRequest{OperationID: q.OperationID, TaskID: q.TaskID, ExpectedDispatchID: q.ExpectedDispatchID, Message: q.Message})
	} else {
		out, err = c.ContinueExact(ctx, control.ContinueExactRequest{OperationID: q.OperationID, TaskID: q.TaskID, ExpectedDispatchID: q.ExpectedDispatchID, Message: q.Message})
	}
	return mutation(out, err, q.TaskID, q.OperationID, action)
}
