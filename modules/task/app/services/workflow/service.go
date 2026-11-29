// Package workflow coordinates a finite plan over the existing Task owner.
// It owns no journal, provider loop, authority issuer, or ambient scheduler.
package workflow

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"github.com/legrch/farol/modules/task/app/port"
	wf "github.com/legrch/farol/modules/task/domain/workflow"
)

type Service struct {
	tasks     port.WorkflowTasks
	composer  port.WorkflowComposer
	admission port.WorkflowAdmission
}

func New(tasks port.WorkflowTasks, composer port.WorkflowComposer, admission port.WorkflowAdmission) (*Service, error) {
	if tasks == nil || composer == nil || admission == nil {
		return nil, port.ErrWorkflowUnavailable
	}
	return &Service{tasks, composer, admission}, nil
}

// Engine exposes the finite Service rounds through the consumer-owned
// port.WorkflowEngine, so infrastructure can drive them without importing this
// package. It keeps the positional shape and the report-with-error contract of
// the original rounds.
type Engine struct{ service *Service }

// NewEngine is the port.WorkflowEngines factory implemented by this service.
func NewEngine(tasks port.WorkflowTasks, composer port.WorkflowComposer, admission port.WorkflowAdmission) (port.WorkflowEngine, error) {
	s, err := New(tasks, composer, admission)
	if err != nil {
		return nil, err
	}
	return Engine{s}, nil
}

func (e Engine) Tick(ctx context.Context, p wf.Plan, budget wf.Budget, mode port.WorkflowMode) (port.WorkflowReport, error) {
	out, err := e.service.Tick(ctx, TickCommand{Plan: p, Budget: budget, Mode: mode})
	if out == nil {
		return port.WorkflowReport{}, err
	}
	return out.Report, err
}
func (e Engine) Cancel(ctx context.Context, p wf.Plan) (port.WorkflowReport, error) {
	out, err := e.service.Cancel(ctx, CancelCommand{Plan: p})
	if out == nil {
		return port.WorkflowReport{}, err
	}
	return out.Report, err
}
func (e Engine) Deliver(ctx context.Context, p wf.Plan) (port.WorkflowReport, error) {
	out, err := e.service.Deliver(ctx, DeliverCommand{Plan: p})
	if out == nil {
		return port.WorkflowReport{}, err
	}
	return out.Report, err
}

type view struct {
	outcomes map[string]wf.Outcome
	outputs  map[string]string
	records  map[string]port.WorkflowRecord
}

func validRecord(r port.WorkflowRecord, taskID, operationID, action string) bool {
	if !r.Found {
		return r == (port.WorkflowRecord{})
	}
	if r.TaskID != taskID || r.OperationID != operationID || r.Action != action ||
		(r.State != port.WorkflowKnown && r.State != port.WorkflowUnknown && r.State != port.WorkflowRefused) {
		return false
	}
	if r.State != port.WorkflowKnown {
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
func outcome(r port.WorkflowRecord, expectation wf.Output) wf.Outcome {
	o := wf.Outcome{State: wf.Unknown, CancelRequested: r.CancelRequested}
	if r.State == port.WorkflowUnknown {
		return o
	}
	if r.State == port.WorkflowRefused {
		o.State = wf.Unavailable
		return o
	}
	switch r.Outcome {
	case wf.Running, wf.NeedsInput, wf.Failed, wf.Cancelled:
		o.State = r.Outcome
	case wf.Completed:
		o.State = wf.Completed
		if len(r.Output) > expectation.MaxBytes || !utf8.ValidString(r.Output) ||
			expectation.Kind == wf.OutputJSON && !json.Valid([]byte(r.Output)) {
			o.State = wf.InvalidOutput
		} else {
			o.Accepted = true
		}
	}
	return o
}
func (s *Service) read(ctx context.Context, plan wf.Plan, mode port.WorkflowMode) view {
	v := view{map[string]wf.Outcome{}, map[string]string{}, map[string]port.WorkflowRecord{}}
	for _, step := range plan.Steps {
		r, err := s.tasks.Read(ctx, step.TaskID, step.OperationID)
		if err != nil || !validRecord(r, step.TaskID, step.OperationID, "create") {
			v.outcomes[step.ID] = wf.Outcome{State: wf.Unknown}
			continue
		}
		if !r.Found {
			state := wf.Waiting
			if mode == port.WorkflowReconnect {
				state = wf.Unknown
			}
			v.outcomes[step.ID] = wf.Outcome{State: state}
			continue
		}
		// Observe only a positively known running dispatch, never an unknown call.
		if r.State == port.WorkflowKnown && r.Outcome == wf.Running {
			observed, err := s.tasks.Observe(ctx, step.TaskID)
			if err != nil || observed.TaskID != step.TaskID || observed.DispatchID != step.OperationID || observed.Reference != r.Reference {
				v.outcomes[step.ID] = wf.Outcome{State: wf.Unknown}
				continue
			}
			// Retained original operation, rather than provider ACK, is final evidence.
			// Task's durable observation updates this operation before a successor runs.
			latest, err := s.tasks.Read(ctx, step.TaskID, step.OperationID)
			if err != nil || !validRecord(latest, step.TaskID, step.OperationID, "create") || !latest.Found || latest.State != port.WorkflowKnown || latest.Reference != r.Reference || latest.Outcome != observed.Outcome || latest.Output != observed.Output {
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
		v.outcomes[step.ID] = outcome(r, step.Output)
		if v.outcomes[step.ID].Accepted {
			v.outputs[step.ID] = r.Output
		}
		// Cancellation is a separate operation; a requested ACK isn't terminal.
		cancellation, err := s.tasks.Read(ctx, step.TaskID, step.CancelOperationID)
		if err != nil || !validRecord(cancellation, step.TaskID, step.CancelOperationID, "cancel") {
			o := v.outcomes[step.ID]
			o.CancelRequested = true
			v.outcomes[step.ID] = o
		} else if cancellation.Found && cancellation.State != port.WorkflowRefused {
			o := v.outcomes[step.ID]
			o.CancelRequested = true
			v.outcomes[step.ID] = o
		}
	}
	return v
}
func (s *Service) report(ctx context.Context, p wf.Plan, v view) port.WorkflowReport {
	out := port.WorkflowReport{WorkflowID: p.ID}
	for _, step := range p.Steps {
		o := v.outcomes[step.ID]
		row := port.WorkflowProgress{StepID: step.ID, TaskID: step.TaskID, OperationID: step.OperationID, State: o.State, Accepted: o.Accepted, CancelRequested: false, Cancellation: port.WorkflowCancellationPending, Delivery: port.WorkflowDeliveryPending}
		cancel, cancelErr := s.tasks.Read(ctx, step.TaskID, step.CancelOperationID)
		switch {
		case cancelErr != nil || !validRecord(cancel, step.TaskID, step.CancelOperationID, "cancel"):
			row.Cancellation = port.WorkflowCancellationUnknown
		case cancel.Found && cancel.State == port.WorkflowKnown:
			original, found := v.records[step.ID]
			if found && cancel.Reference == original.Reference {
				row.Cancellation = port.WorkflowCancellationAcknowledged
				row.CancelRequested = true
			} else {
				row.Cancellation = port.WorkflowCancellationUnknown
			}
		case cancel.Found && cancel.State == port.WorkflowRefused:
			row.Cancellation = port.WorkflowCancellationRefused
		case cancel.Found:
			row.Cancellation = port.WorkflowCancellationUnknown
		}
		r, err := s.tasks.Read(ctx, step.TaskID, step.DeliveryOperationID)
		switch {
		case err != nil || !validRecord(r, step.TaskID, step.DeliveryOperationID, "deliver"):
			row.Delivery = port.WorkflowDeliveryUnknown
		case r.Found && r.State == port.WorkflowKnown:
			// A delivery receipt is independent from the child completion receipt.
			original, found := v.records[step.ID]
			if found && r.Reference == original.Reference {
				row.Delivery = port.WorkflowDeliveryAcknowledged
			} else {
				row.Delivery = port.WorkflowDeliveryUnknown
			}
		case r.Found && r.State == port.WorkflowRefused:
			row.Delivery = port.WorkflowDeliveryRefused
		case r.Found:
			row.Delivery = port.WorkflowDeliveryUnknown
		}
		out.Steps = append(out.Steps, row)
	}
	return out
}
func (s *Service) capture(ctx context.Context, p wf.Plan) (wf.Plan, error) {
	if ctx == nil {
		return wf.Plan{}, port.ErrWorkflowInvalid
	}
	if s == nil || s.tasks == nil || s.composer == nil || s.admission == nil {
		return wf.Plan{}, port.ErrWorkflowUnavailable
	}
	if err := ctx.Err(); err != nil {
		return wf.Plan{}, err
	}
	captured, err := wf.Capture(p)
	if err != nil {
		return wf.Plan{}, port.ErrWorkflowInvalid
	}
	return captured, nil
}
