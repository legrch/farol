// Package fence publishes Computer's execution fence to the owner of the
// summary-only phases: it raises the fence for one operation and lowers it
// again, and Computer's tools are refused while it stands. It is not registered
// with desktop IPC or any tool.
package fence

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Phase is one summary-only phase that may be running.
type Phase struct {
	OperationID string
	TaskID      string
}

// owner is what this contract asks of the fence capability.
type owner interface {
	Raise(context.Context, fence.Operation) error
	Lower(ctx context.Context, operationID string) error
	Release(ctx context.Context, taskID string) error
	Reconcile(context.Context, []fence.Operation) error
	Standing(context.Context) (bool, error)
}

// Server is the fence of one launch root.
type Server struct {
	owner owner
}

// New publishes the fence of the capability that also admits its connector calls.
func New(service owner) *Server {
	return &Server{owner: service}
}

type RaiseRequest struct {
	Phase Phase
}

type RaiseResponse struct{}

// Raise fences execution for one phase. An unknown outcome counts as raised.
func (c *Server) Raise(ctx context.Context, request RaiseRequest) (*RaiseResponse, error) {
	if err := c.owner.Raise(ctx, operation(request.Phase)); err != nil {
		return nil, err
	}
	return &RaiseResponse{}, nil
}

type LowerRequest struct {
	OperationID string
}

type LowerResponse struct{}

// Lower removes the record of exactly this operation.
func (c *Server) Lower(ctx context.Context, request LowerRequest) (*LowerResponse, error) {
	if err := c.owner.Lower(ctx, request.OperationID); err != nil {
		return nil, err
	}
	return &LowerResponse{}, nil
}

type ReleaseRequest struct {
	TaskID string
}

type ReleaseResponse struct{}

// Release lowers every phase of a task that ends.
func (c *Server) Release(ctx context.Context, request ReleaseRequest) (*ReleaseResponse, error) {
	if err := c.owner.Release(ctx, request.TaskID); err != nil {
		return nil, err
	}
	return &ReleaseResponse{}, nil
}

type ReconcileRequest struct {
	Unresolved []Phase
}

type ReconcileResponse struct{}

// Reconcile brings the fence in line with the phases that may still be running.
func (c *Server) Reconcile(ctx context.Context, request ReconcileRequest) (*ReconcileResponse, error) {
	unresolved := make([]fence.Operation, len(request.Unresolved))
	for i, phase := range request.Unresolved {
		unresolved[i] = operation(phase)
	}
	if err := c.owner.Reconcile(ctx, unresolved); err != nil {
		return nil, err
	}
	return &ReconcileResponse{}, nil
}

type StandingRequest struct{}

type StandingResponse struct {
	Recorded bool
}

// Standing says whether any phase has a record that stands.
func (c *Server) Standing(ctx context.Context, _ StandingRequest) (*StandingResponse, error) {
	recorded, err := c.owner.Standing(ctx)
	if err != nil {
		return nil, err
	}
	return &StandingResponse{Recorded: recorded}, nil
}

func operation(phase Phase) fence.Operation {
	return fence.Operation{
		ID:   phase.OperationID,
		Task: phase.TaskID,
	}
}
