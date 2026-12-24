package mutation

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
)

// connectorExecutor and connectorObserver are what this contract asks of the
// selected connector owner.
type connectorExecutor interface {
	Check(context.Context, app.ConnectorCommand) error
	Execute(context.Context, app.ConnectorCommand) (*app.ConnectorResult, error)
}
type connectorObserver interface {
	Observe(context.Context, app.ConnectorObservation) (*app.ConnectorResult, error)
}

// Composition selects either one execution facade or a current read-only
// observer. Requests cannot select an owner, origin, generation or write lease.
type ConnectorContract struct {
	executor connectorExecutor
	observer connectorObserver
}

func NewConnectorExecution(service connectorExecutor) *ConnectorContract {
	// A nil service must stay absent so that every operation refuses it.
	if service == (*app.ConnectorService)(nil) {
		return &ConnectorContract{}
	}
	return &ConnectorContract{executor: service}
}

func NewConnectorObservation(observer connectorObserver) *ConnectorContract {
	// A nil observer must stay absent so that Observe refuses it.
	if observer == (*app.ConnectorObserver)(nil) {
		return &ConnectorContract{}
	}
	return &ConnectorContract{observer: observer}
}

type ConnectorRequest struct {
	WorkspaceID string
	Operation   Operation
}

type ConnectorObservation struct{ WorkspaceID, RelativePath string }

// ConnectorOrigin is content-free original host/call correlation, not current
// authority. Its values are independent of the app and domain DTOs.
type ConnectorOrigin struct {
	BuildID, BackendGeneration, RuntimeID            string
	ConnectorGeneration                              uint64
	SessionID, TaskID, ParticipantID, TurnID, CallID string
	TaskEpoch, Generation                            uint64
	Operation                                        string
}

type ConnectorResponse struct {
	OperationID, WorkspaceID, RelativePath string
	ComputerGeneration                     uint64
	Origin                                 ConnectorOrigin
	Phase, Publication                     string
	Receipt                                *Receipt
	Failure                                *OutcomeFailure
}

// ValidateConnectorRequest checks shape only; it selects no execution authority.
func ValidateConnectorRequest(r ConnectorRequest) error {
	if err := app.ValidateOwnerRequest(app.OwnerCommand{WorkspaceID: r.WorkspaceID, Operation: toAppOperation(r.Operation)}); err != nil {
		return ownerBoundary(err)
	}
	return nil
}

// Check has no journal/native mutation effects and never renews the selected
// execution lease. A successful check does not replace Execute's current guards.
func (c *ConnectorContract) Check(ctx context.Context, r ConnectorRequest) error {
	if c == nil || c.executor == nil {
		return ownerBoundary(nil)
	}
	if err := c.executor.Check(ctx, app.ConnectorCommand{WorkspaceID: r.WorkspaceID, Operation: toAppOperation(r.Operation)}); err != nil {
		return ownerBoundary(err)
	}
	return nil
}

func (c *ConnectorContract) Execute(ctx context.Context, r ConnectorRequest) (*ConnectorResponse, error) {
	if c == nil || c.executor == nil {
		return nil, ownerBoundary(nil)
	}
	out, err := c.executor.Execute(ctx, app.ConnectorCommand{WorkspaceID: r.WorkspaceID, Operation: toAppOperation(r.Operation)})
	if err != nil {
		return nil, ownerBoundary(err)
	}
	return connectorResult(out)
}

func (c *ConnectorContract) Observe(ctx context.Context, r ConnectorObservation) (*ConnectorResponse, error) {
	if c == nil || c.observer == nil {
		return nil, ownerBoundary(nil)
	}
	out, err := c.observer.Observe(ctx, app.ConnectorObservation{WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath})
	if err != nil {
		return nil, ownerBoundary(err)
	}
	return connectorResult(out)
}

func connectorResult(r *app.ConnectorResult) (*ConnectorResponse, error) {
	if r == nil {
		return nil, ownerBoundary(nil)
	}
	o := r.Origin
	out := &ConnectorResponse{
		OperationID: r.OperationID, WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath,
		ComputerGeneration: r.ComputerGeneration, Phase: r.Phase, Publication: r.Publication,
		Origin: ConnectorOrigin{
			BuildID: o.BuildID, BackendGeneration: o.BackendGeneration, RuntimeID: o.RuntimeID,
			ConnectorGeneration: o.ConnectorGeneration, SessionID: o.SessionID, TaskID: o.TaskID,
			ParticipantID: o.ParticipantID, TurnID: o.TurnID, CallID: o.CallID,
			TaskEpoch: o.TaskEpoch, Generation: o.Generation, Operation: string(o.Operation),
		},
	}
	if v := r.Receipt; v != nil {
		out.Receipt = &Receipt{Operation: v.Operation, RelativePath: v.RelativePath, Bytes: v.Bytes, Replacements: v.Replacements, BeforeSHA256: cloneHash(v.BeforeSHA256), AfterSHA256: v.AfterSHA256}
	}
	if v := r.Failure; v != nil {
		out.Failure = &OutcomeFailure{Code: v.Code, Source: v.Source, Retry: "never"}
	}
	return out, nil
}
