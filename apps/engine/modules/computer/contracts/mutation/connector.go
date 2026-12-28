package mutation

import (
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
)

type ConnectorRequest struct {
	WorkspaceID string
	Operation   Operation
}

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

func connectorResult(r *app.ConnectorResult) (*ConnectorResponse, error) {
	if r == nil {
		return nil, boundary(nil)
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
