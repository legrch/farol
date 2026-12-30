package workflow

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// CancelCommand names the immutable plan whose known running children are cancelled.
type CancelCommand struct{ Plan wf.Plan }

// CancelResult is the progress report after the cancellation round.
type CancelResult struct{ Report wf.Report }

// Cancel requests supported cancellation of known running children. Closed-parent
// admission still belongs to Task; failure never becomes terminal evidence.
func (s *Service) Cancel(ctx context.Context, req CancelCommand) (*CancelResult, error) {
	p := req.Plan
	p, err := s.capture(ctx, p)
	if err != nil {
		return nil, err
	}
	v := s.read(ctx, p, wf.Reconnect)
	for _, step := range p.Steps {
		o := v.outcomes[step.ID]
		if o.State != wf.Running || o.CancelRequested {
			continue
		}
		original, err := s.tasks.Read(ctx, step.TaskID, step.CancelOperationID)
		if err != nil || !original.Answers(step.TaskID, step.CancelOperationID, "cancel") || original.Found {
			continue
		}
		r, err := s.tasks.Cancel(ctx, capability.WorkflowTarget{TaskID: step.TaskID, OperationID: step.CancelOperationID, ExpectedDispatchID: step.OperationID, Reference: v.records[step.ID].Reference})
		// Treat ambiguous cancellation as requested; never send it again via another key.
		o.CancelRequested = true
		if err == nil && r.Answers(step.TaskID, step.CancelOperationID, "cancel") && r.Found && r.State == wf.ReceiptRefused {
			o.CancelRequested = false
		}
		v.outcomes[step.ID] = o
	}
	return &CancelResult{Report: s.report(ctx, p, v)}, nil
}

func (e engine) Cancel(ctx context.Context, p wf.Plan) (wf.Report, error) {
	out, err := e.service.Cancel(ctx, CancelCommand{Plan: p})
	if out == nil {
		return wf.Report{}, err
	}
	return out.Report, err
}
