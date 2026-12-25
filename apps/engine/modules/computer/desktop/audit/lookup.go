package audit

import (
	"context"
	"encoding/json"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// authority asks the current path authority for its binding of one read. An
// answer that is not a grant is no authority.
func authority(authorize envelope.Method, request envelope.Request, read wire.ComputerReadRequest) func(context.Context) string {
	return func(ctx context.Context) string {
		body, err := json.Marshal(read)
		if err != nil || authorize.Handle == nil {
			return ""
		}
		out, err := authorize.Handle(ctx, envelope.Request{RequestID: request.RequestID, Body: body})
		if err != nil || out == nil || out.Status != "ok" {
			return ""
		}
		var granted wire.ComputerReadDiagnosticAuthorizationResponse
		if json.Unmarshal(out.Data, &granted) != nil {
			return ""
		}
		return granted.DiagnosticBinding
	}
}

func (l Log) lookup(authorize envelope.Method) func(context.Context, envelope.Request, wire.OperationLogLookupRequest) (*envelope.Outcome, error) {
	return func(ctx context.Context, request envelope.Request, value wire.OperationLogLookupRequest) (*envelope.Outcome, error) {
		result, err := l.Service.Lookup(ctx, service.LookupQuery{Writer: value.Writer, Counters: value.Diagnostics, RequestID: value.RequestId,
			WorkspaceID: value.Read.WorkspaceId, RelativePath: value.Read.RelativePath, Authorize: authority(authorize, request, value.Read)})
		if err != nil {
			return envelope.Result(nil, err)
		}
		response := wire.OperationLogLookupResponse{Status: result.Status}
		if result.Status == service.Found {
			response.Stage, response.Reason = &result.Stage, &result.Reason
		}
		return envelope.Result(response, nil)
	}
}
