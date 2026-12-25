package workflow

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	wf "github.com/legrch/farol/apps/engine/modules/task/domain/workflow"
)

// FollowCommand carries the explicit caller-selected continuation of one step.
type FollowCommand struct {
	Plan    wf.Plan
	StepID  string
	Request capability.WorkflowFollowup
}

// FollowResult is the original Task evidence of the continuation operation.
type FollowResult struct{ Record capability.WorkflowRecord }

// Follow is explicit caller-selected continuation, never automatic crash resume.
// The caller must retain this operation ID and obtain a fresh upstream selected
// Task route. It cannot change the immutable workflow's original dispatch.
func (s *Service) Follow(ctx context.Context, req FollowCommand) (*FollowResult, error) {
	p, stepID, request := req.Plan, req.StepID, req.Request
	p, err := s.capture(ctx, p)
	if err != nil {
		return nil, err
	}
	var step wf.Step
	for _, candidate := range p.Steps {
		if candidate.ID == stepID {
			step = candidate
			break
		}
	}
	if step.ID == "" || request.TaskID != step.TaskID || request.ExpectedDispatchID != step.OperationID || !wf.ID(request.OperationID) || request.OperationID == step.OperationID || request.OperationID == step.CancelOperationID || request.OperationID == step.DeliveryOperationID || request.Message == "" || len(request.Message) > 32768 || !utf8.ValidString(request.Message) || strings.ContainsRune(request.Message, 0) {
		return nil, wf.ErrWorkflowInvalid
	}
	// No selected operation may collide with any other workflow step.
	for _, other := range p.Steps {
		if request.OperationID == other.OperationID || request.OperationID == other.CancelOperationID || request.OperationID == other.DeliveryOperationID {
			return nil, wf.ErrWorkflowInvalid
		}
	}
	prior, err := s.tasks.Read(ctx, step.TaskID, request.OperationID)
	action := "continue"
	if request.Resume {
		action = "resume"
	}
	if err != nil || !validRecord(prior, step.TaskID, request.OperationID, action) {
		return nil, wf.ErrWorkflowUnknown
	}
	if prior.Found {
		// Read does not verify a newly supplied message fingerprint. Return the
		// original evidence with refusal, rather than attributing it to new content.
		// ReadFollowup is the explicit content-free reconnect path.
		return &FollowResult{Record: prior}, wf.ErrWorkflowState
	}
	old, err := s.tasks.Read(ctx, step.TaskID, step.OperationID)
	if err != nil || !validRecord(old, step.TaskID, step.OperationID, "create") || !old.Found || old.State != capability.WorkflowKnown || (old.Outcome != wf.Completed && old.Outcome != wf.Failed && old.Outcome != wf.Cancelled) {
		return nil, wf.ErrWorkflowState
	}
	delivered, err := s.tasks.Read(ctx, step.TaskID, step.DeliveryOperationID)
	if err != nil || !validRecord(delivered, step.TaskID, step.DeliveryOperationID, "deliver") || !delivered.Found || delivered.State != capability.WorkflowKnown || delivered.Reference != old.Reference {
		return nil, wf.ErrWorkflowState
	}
	called := false
	var result capability.WorkflowRecord
	err = s.admission.Do(ctx, p.Parent, step.TaskID, func() error {
		if called {
			return wf.ErrWorkflowState
		}
		called = true
		var effectErr error
		result, effectErr = s.tasks.Followup(ctx, request)
		return effectErr
	})
	if err != nil || !called || !result.Found || !validRecord(result, step.TaskID, request.OperationID, action) {
		return nil, wf.ErrWorkflowUnknown
	}
	return &FollowResult{Record: result}, nil
}

// ReadFollowupQuery names a continuation operation to reconnect without content.
type ReadFollowupQuery struct {
	Plan        wf.Plan
	StepID      string
	OperationID string
	Resume      bool
}

// ReadFollowupResult is the original Task evidence of that operation.
type ReadFollowupResult struct{ Record capability.WorkflowRecord }

// ReadFollowup returns only original evidence, without accepting a new message,
// dispatching, restoring admission or silently validating changed content.
func (s *Service) ReadFollowup(ctx context.Context, req ReadFollowupQuery) (*ReadFollowupResult, error) {
	p, stepID, operationID, resume := req.Plan, req.StepID, req.OperationID, req.Resume
	p, err := s.capture(ctx, p)
	if err != nil {
		return nil, err
	}
	if !wf.ID(operationID) {
		return nil, wf.ErrWorkflowInvalid
	}
	var step wf.Step
	for _, candidate := range p.Steps {
		if operationID == candidate.OperationID || operationID == candidate.CancelOperationID || operationID == candidate.DeliveryOperationID {
			return nil, wf.ErrWorkflowInvalid
		}
		if candidate.ID == stepID {
			step = candidate
		}
	}
	if step.ID == "" {
		return nil, wf.ErrWorkflowInvalid
	}
	action := "continue"
	if resume {
		action = "resume"
	}
	r, err := s.tasks.Read(ctx, step.TaskID, operationID)
	if err != nil || !validRecord(r, step.TaskID, operationID, action) {
		return nil, wf.ErrWorkflowUnknown
	}
	return &ReadFollowupResult{Record: r}, nil
}
