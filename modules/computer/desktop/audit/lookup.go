package audit

import (
	"context"
	"encoding/json"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/computer/app/services/audit"
	"github.com/legrch/farol/transport/desktop"
)

// authority asks the current path authority for its binding of one read. An
// answer that is not a grant is no authority.
func authority(authorize desktop.Method, request desktop.Request, read wire.ComputerReadRequest) func(context.Context) string {
	return func(ctx context.Context) string {
		body, err := json.Marshal(read)
		if err != nil || authorize.Handle == nil {
			return ""
		}
		out, err := authorize.Handle(ctx, desktop.Request{RequestID: request.RequestID, Body: body})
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

func (l Log) lookup(authorize desktop.Method) func(context.Context, desktop.Request, wire.OperationLogLookupRequest) (*desktop.Outcome, error) {
	return func(ctx context.Context, request desktop.Request, value wire.OperationLogLookupRequest) (*desktop.Outcome, error) {
		result, err := l.Service.Lookup(ctx, service.LookupQuery{Writer: value.Writer, Counters: value.Diagnostics, RequestID: value.RequestId,
			WorkspaceID: value.Read.WorkspaceId, RelativePath: value.Read.RelativePath, Authorize: authority(authorize, request, value.Read)})
		if err != nil {
			return desktop.Result(nil, err)
		}
		response := wire.OperationLogLookupResponse{Status: result.Status}
		if result.Status == service.Found {
			response.Stage, response.Reason = &result.Stage, &result.Reason
		}
		return desktop.Result(response, nil)
	}
}
