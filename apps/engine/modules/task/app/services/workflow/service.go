// Package workflow coordinates a finite plan over the existing Task owner.
// It owns no journal, provider loop, authority issuer, or ambient scheduler.
package workflow

import (
	"context"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

type Service struct {
	tasks     capability.WorkflowTasks
	composer  capability.WorkflowComposer
	admission capability.WorkflowAdmission
	outputs   capability.WorkflowOutputs
}

func New(tasks capability.WorkflowTasks, composer capability.WorkflowComposer, admission capability.WorkflowAdmission, outputs capability.WorkflowOutputs) (*Service, error) {
	if tasks == nil || composer == nil || admission == nil || outputs == nil {
		return nil, wf.ErrWorkflowUnavailable
	}
	return &Service{tasks, composer, admission, outputs}, nil
}

// Engine exposes the finite Service rounds through the consumer-owned
// capability.WorkflowEngine, so infrastructure can drive them without importing this
// package. It keeps the positional shape and the report-with-error contract of
// the original rounds.
type Engine struct{ service *Service }

// Engines is the capability.WorkflowEngines factory implemented by this service.
// Every engine it builds reads child output through outputs.
func Engines(outputs capability.WorkflowOutputs) capability.WorkflowEngines {
	return func(tasks capability.WorkflowTasks, composer capability.WorkflowComposer, admission capability.WorkflowAdmission) (capability.WorkflowEngine, error) {
		s, err := New(tasks, composer, admission, outputs)
		if err != nil {
			return nil, err
		}
		return Engine{s}, nil
	}
}

func (e Engine) Tick(ctx context.Context, p wf.Plan, budget wf.Budget, mode capability.WorkflowMode) (capability.WorkflowReport, error) {
	out, err := e.service.Tick(ctx, TickCommand{Plan: p, Budget: budget, Mode: mode})
	if out == nil {
		return capability.WorkflowReport{}, err
	}
	return out.Report, err
}
func (e Engine) Cancel(ctx context.Context, p wf.Plan) (capability.WorkflowReport, error) {
	out, err := e.service.Cancel(ctx, CancelCommand{Plan: p})
	if out == nil {
		return capability.WorkflowReport{}, err
	}
	return out.Report, err
}
func (e Engine) Deliver(ctx context.Context, p wf.Plan) (capability.WorkflowReport, error) {
	out, err := e.service.Deliver(ctx, DeliverCommand{Plan: p})
	if out == nil {
		return capability.WorkflowReport{}, err
	}
	return out.Report, err
}

type view struct {
	outcomes map[string]wf.Outcome
	outputs  map[string]string
	records  map[string]capability.WorkflowRecord
}

func validRecord(r capability.WorkflowRecord, taskID, operationID, action string) bool {
	if !r.Found {
		return r == (capability.WorkflowRecord{})
	}
	if r.TaskID != taskID || r.OperationID != operationID || r.Action != action ||
		(r.State != capability.WorkflowKnown && r.State != capability.WorkflowUnknown && r.State != capability.WorkflowRefused) {
		return false
	}
	if r.State != capability.WorkflowKnown {
		return true
	}
	codex := wf.ID(r.Reference.ThreadID) && wf.ID(r.Reference.TurnID) && r.Reference.SessionID == "" && r.Reference.InvocationID == ""
	claude := wf.ID(r.Reference.SessionID) && wf.ID(r.Reference.InvocationID) && r.Reference.ThreadID == "" && r.Reference.TurnID == ""
	if !codex && !claude {
		return false
	}
	if action == "deliver" {
		return true
	}
	if action == "cancel" {
		return r.CancelRequested && r.Outcome == wf.Running
	}
	return r.Outcome == wf.Running || r.Outcome == wf.Completed || r.Outcome == wf.Failed || r.Outcome == wf.Cancelled || r.Outcome == wf.NeedsInput
}
func (s *Service) outcome(r capability.WorkflowRecord, expectation wf.Output) wf.Outcome {
	o := wf.Outcome{State: wf.Unknown, CancelRequested: r.CancelRequested}
	if r.State == capability.WorkflowUnknown {
		return o
	}
	if r.State == capability.WorkflowRefused {
		o.State = wf.Unavailable
		return o
	}
	switch r.Outcome {
	case wf.Running, wf.NeedsInput, wf.Failed, wf.Cancelled:
		o.State = r.Outcome
	case wf.Completed:
		o.State = wf.Completed
		if len(r.Output) > expectation.MaxBytes || !utf8.ValidString(r.Output) ||
			expectation.Kind == wf.OutputJSON && !s.outputs.Document(r.Output) {
			o.State = wf.InvalidOutput
		} else {
			o.Accepted = true
		}
	}
	return o
}
func (s *Service) read(ctx context.Context, plan wf.Plan, mode capability.WorkflowMode) view {
	v := view{map[string]wf.Outcome{}, map[string]string{}, map[string]capability.WorkflowRecord{}}
	for _, step := range plan.Steps {
		r, err := s.tasks.Read(ctx, step.TaskID, step.OperationID)
		if err != nil || !validRecord(r, step.TaskID, step.OperationID, "create") {
			v.outcomes[step.ID] = wf.Outcome{State: wf.Unknown}
			continue
		}
		if !r.Found {
			state := wf.Waiting
			if mode == capability.WorkflowReconnect {
				state = wf.Unknown
			}
			v.outcomes[step.ID] = wf.Outcome{State: state}
			continue
		}
		// Observe only a positively known running dispatch, never an unknown call.
		if r.State == capability.WorkflowKnown && r.Outcome == wf.Running {
			observed, err := s.tasks.Observe(ctx, step.TaskID)
			if err != nil || observed.TaskID != step.TaskID || observed.DispatchID != step.OperationID || observed.Reference != r.Reference {
				v.outcomes[step.ID] = wf.Outcome{State: wf.Unknown}
				continue
			}
			// Retained original operation, rather than provider ACK, is final evidence.
			// Task's durable observation updates this operation before a successor runs.
			latest, err := s.tasks.Read(ctx, step.TaskID, step.OperationID)
			if err != nil || !validRecord(latest, step.TaskID, step.OperationID, "create") || !latest.Found || latest.State != capability.WorkflowKnown || latest.Reference != r.Reference || latest.Outcome != observed.Outcome || latest.Output != observed.Output {
				v.outcomes[step.ID] = wf.Outcome{State: wf.Unknown}
				continue
			}
			if latest.Outcome == wf.Completed && !observed.Retained {
				v.outcomes[step.ID] = wf.Outcome{State: wf.Unknown}
				continue
			}
			r = latest
		}
		v.records[step.ID] = r
		v.outcomes[step.ID] = s.outcome(r, step.Output)
		if v.outcomes[step.ID].Accepted {
			v.outputs[step.ID] = r.Output
		}
		// Cancellation is a separate operation; a requested ACK isn't terminal.
		cancellation, err := s.tasks.Read(ctx, step.TaskID, step.CancelOperationID)
		if err != nil || !validRecord(cancellation, step.TaskID, step.CancelOperationID, "cancel") {
			o := v.outcomes[step.ID]
			o.CancelRequested = true
			v.outcomes[step.ID] = o
		} else if cancellation.Found && cancellation.State != capability.WorkflowRefused {
			o := v.outcomes[step.ID]
			o.CancelRequested = true
			v.outcomes[step.ID] = o
		}
	}
	return v
}
func (s *Service) report(ctx context.Context, p wf.Plan, v view) capability.WorkflowReport {
	out := capability.WorkflowReport{WorkflowID: p.ID}
	for _, step := range p.Steps {
		o := v.outcomes[step.ID]
		row := capability.WorkflowProgress{StepID: step.ID, TaskID: step.TaskID, OperationID: step.OperationID, State: o.State, Accepted: o.Accepted, CancelRequested: false, Cancellation: capability.WorkflowCancellationPending, Delivery: capability.WorkflowDeliveryPending}
		cancel, cancelErr := s.tasks.Read(ctx, step.TaskID, step.CancelOperationID)
		switch {
		case cancelErr != nil || !validRecord(cancel, step.TaskID, step.CancelOperationID, "cancel"):
			row.Cancellation = capability.WorkflowCancellationUnknown
		case cancel.Found && cancel.State == capability.WorkflowKnown:
			original, found := v.records[step.ID]
			if found && cancel.Reference == original.Reference {
				row.Cancellation = capability.WorkflowCancellationAcknowledged
				row.CancelRequested = true
			} else {
				row.Cancellation = capability.WorkflowCancellationUnknown
			}
		case cancel.Found && cancel.State == capability.WorkflowRefused:
			row.Cancellation = capability.WorkflowCancellationRefused
		case cancel.Found:
			row.Cancellation = capability.WorkflowCancellationUnknown
		}
		r, err := s.tasks.Read(ctx, step.TaskID, step.DeliveryOperationID)
		switch {
		case err != nil || !validRecord(r, step.TaskID, step.DeliveryOperationID, "deliver"):
			row.Delivery = capability.WorkflowDeliveryUnknown
		case r.Found && r.State == capability.WorkflowKnown:
			// A delivery receipt is independent from the child completion receipt.
			original, found := v.records[step.ID]
			if found && r.Reference == original.Reference {
				row.Delivery = capability.WorkflowDeliveryAcknowledged
			} else {
				row.Delivery = capability.WorkflowDeliveryUnknown
			}
		case r.Found && r.State == capability.WorkflowRefused:
			row.Delivery = capability.WorkflowDeliveryRefused
		case r.Found:
			row.Delivery = capability.WorkflowDeliveryUnknown
		}
		out.Steps = append(out.Steps, row)
	}
	return out
}
func (s *Service) capture(ctx context.Context, p wf.Plan) (wf.Plan, error) {
	if ctx == nil {
		return wf.Plan{}, wf.ErrWorkflowInvalid
	}
	if s == nil || s.tasks == nil || s.composer == nil || s.admission == nil || s.outputs == nil {
		return wf.Plan{}, wf.ErrWorkflowUnavailable
	}
	if err := ctx.Err(); err != nil {
		return wf.Plan{}, err
	}
	captured, err := wf.Capture(p)
	if err != nil {
		return wf.Plan{}, wf.ErrWorkflowInvalid
	}
	return captured, nil
}
