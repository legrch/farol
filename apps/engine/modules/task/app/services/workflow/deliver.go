package workflow

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// DeliverCommand names the immutable plan whose outcomes are sent to the parent.
type DeliverCommand struct{ Plan wf.Plan }

// DeliverResult is the progress report after the delivery round.
type DeliverResult struct{ Report wf.Report }

// Deliver sends accepted completions and known failed/interrupted/needs-input
// outcomes through Task's original durable parent route. Merely reading progress never sends or acknowledges a result.
func (s *Service) Deliver(ctx context.Context, req DeliverCommand) (*DeliverResult, error) {
	p := req.Plan
	p, err := s.capture(ctx, p)
	if err != nil {
		return nil, err
	}
	v := s.read(ctx, p, wf.Reconnect)
	for _, step := range p.Steps {
		o := v.outcomes[step.ID]
		if !o.Accepted && o.State != wf.Failed && o.State != wf.Cancelled && o.State != wf.NeedsInput {
			continue
		}
		r, err := s.tasks.Read(ctx, step.TaskID, step.DeliveryOperationID)
		if err != nil || !r.Answers(step.TaskID, step.DeliveryOperationID, "deliver") || r.Found {
			continue
		}
		// Ignore the outward ACK: the report reads the original durable operation.
		_, _ = s.tasks.Deliver(ctx, capability.WorkflowTarget{TaskID: step.TaskID, OperationID: step.DeliveryOperationID, ExpectedDispatchID: step.OperationID, Reference: v.records[step.ID].Reference})
	}
	return &DeliverResult{Report: s.report(ctx, p, v)}, nil
}

func (e engine) Deliver(ctx context.Context, p wf.Plan) (wf.Report, error) {
	out, err := e.service.Deliver(ctx, DeliverCommand{Plan: p})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}
