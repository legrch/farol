package workspace

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// ReadAuthorization checks current authority over one whole read. It never opens
// the requested path and cannot turn a refusal into a repeated read. It is no
// method of the contract: the operations log alone asks it, in this process.
func ReadAuthorization(resolve workspacect.Factory[workspacect.ReadRequest]) desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		data, err := authorizeRead(ctx, resolve, request)
		if err != nil {
			return desktop.Result(nil, err)
		}
		return &desktop.Outcome{Status: "ok", Data: data}, nil
	}}
}

func authorizeRead(ctx context.Context, resolve workspacect.Factory[workspacect.ReadRequest], request desktop.Request) (json.RawMessage, error) {
	body, err := reading.admit(request, wire.Context{})
	if err != nil {
		return nil, err
	}
	if body.Range != nil {
		return nil, reading.refuse(nil, reading.invalid, "transport")
	}
	if resolve == nil {
		return nil, errUnavailable
	}
	input := workspacect.ReadRequest{OwnerID: body.OwnerId, SessionID: body.SessionId, TaskID: body.TaskId, TaskEpoch: desktop.Uint(body.TaskEpoch), ParticipantID: body.ParticipantId,
		TurnID: body.TurnId, Generation: desktop.Uint(body.Generation), CallID: body.CallId, WorkspaceID: body.WorkspaceId, RelativePath: body.RelativePath}
	contract, err := resolve(ctx, input)
	var binding string
	if err == nil && contract != nil {
		binding, err = contract.AuthorizeReadDiagnostic(ctx, input)
	}
	if err != nil {
		if refused := reading.classified(body, err); refused != nil {
			return nil, refused
		}
		return nil, failure.Wrap(failure.Unknown, "computer_workspace_unknown", err)
	}
	if contract == nil {
		return nil, errUnavailable
	}
	data, err := json.Marshal(wire.ComputerReadDiagnosticAuthorizationResponse{Request: *body, DiagnosticBinding: binding})
	if err != nil {
		return nil, err
	}
	if wire.Validate("ComputerReadDiagnosticAuthorizationResponse", data) != nil {
		return nil, errInvalid
	}
	return data, nil
}
