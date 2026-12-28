// Package fence publishes Computer's execution fence to the owner of the
// summary-only phases: it raises the fence for one operation and lowers it
// again, and Computer's tools are refused while it stands. It is not registered
// with desktop IPC or any tool.
package fence

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// Phase is one summary-only phase that may be running.
type Phase struct{ OperationID, TaskID string }

// owner is what this contract asks of the fence service.
type owner interface {
	Raise(context.Context, app.RaiseCommand) (*app.RaiseResult, error)
	Lower(context.Context, app.LowerCommand) (*app.LowerResult, error)
	Release(context.Context, app.ReleaseCommand) (*app.ReleaseResult, error)
	Reconcile(context.Context, app.ReconcileCommand) (*app.ReconcileResult, error)
	Standing(context.Context, app.StandingQuery) (*app.StandingResult, error)
}

// Contract is the fence of one launch root.
type Contract struct{ owner owner }

// New publishes the fence of the service that also admits its connector calls.
func New(service owner) *Contract { return &Contract{owner: service} }

type RaiseRequest struct{ Phase Phase }

type RaiseResponse struct{}

// Raise fences execution for one phase. An unknown outcome counts as raised.
func (c *Contract) Raise(ctx context.Context, request RaiseRequest) (*RaiseResponse, error) {
	if _, err := c.owner.Raise(ctx, app.RaiseCommand{Operation: operation(request.Phase)}); err != nil {
		return nil, err
	}
	return &RaiseResponse{}, nil
}

type LowerRequest struct{ OperationID string }

type LowerResponse struct{}

// Lower removes the record of exactly this operation.
func (c *Contract) Lower(ctx context.Context, request LowerRequest) (*LowerResponse, error) {
	if _, err := c.owner.Lower(ctx, app.LowerCommand{OperationID: request.OperationID}); err != nil {
		return nil, err
	}
	return &LowerResponse{}, nil
}

type ReleaseRequest struct{ TaskID string }

type ReleaseResponse struct{}

// Release lowers every phase of a task that ends.
func (c *Contract) Release(ctx context.Context, request ReleaseRequest) (*ReleaseResponse, error) {
	if _, err := c.owner.Release(ctx, app.ReleaseCommand{TaskID: request.TaskID}); err != nil {
		return nil, err
	}
	return &ReleaseResponse{}, nil
}

type ReconcileRequest struct{ Unresolved []Phase }

type ReconcileResponse struct{}

// Reconcile brings the fence in line with the phases that may still be running.
func (c *Contract) Reconcile(ctx context.Context, request ReconcileRequest) (*ReconcileResponse, error) {
	unresolved := make([]domain.Operation, len(request.Unresolved))
	for i, phase := range request.Unresolved {
		unresolved[i] = operation(phase)
	}
	if _, err := c.owner.Reconcile(ctx, app.ReconcileCommand{Unresolved: unresolved}); err != nil {
		return nil, err
	}
	return &ReconcileResponse{}, nil
}

type StandingRequest struct{}

type StandingResponse struct{ Recorded bool }

// Standing says whether any phase has a record that stands.
func (c *Contract) Standing(ctx context.Context, _ StandingRequest) (*StandingResponse, error) {
	standing, err := c.owner.Standing(ctx, app.StandingQuery{})
	if err != nil {
		return nil, err
	}
	return &StandingResponse{Recorded: standing.Recorded}, nil
}

func operation(phase Phase) domain.Operation {
	return domain.Operation{ID: phase.OperationID, Task: phase.TaskID}
}
