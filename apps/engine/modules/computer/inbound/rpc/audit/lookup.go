package audit

import (
	"context"
	"encoding/json"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

var looking = invocation.Call[wire.OperationLogLookupRequest, *computerv1.OperationLogLookupResponse]{
	Request: "OperationLogLookupRequest", Response: "OperationLogLookupResponse", Ended: ended[wire.OperationLogLookupRequest],
}

type authorityKey struct{}

// under serves the lookup under the path authority of its peer. That authority is
// of one attachment and the server is of all, so a call carries it.
func under(authorize envelope.Method, served invocation.Served) invocation.Served {
	return func(method rpc.Method) envelope.Method {
		looked := served(method)
		handle := looked.Handle
		looked.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			return handle(context.WithValue(ctx, authorityKey{}, authority(authorize, request)), request)
		}
		return looked
	}
}

// authority asks authorize for its binding of the read that request names. An
// answer that is not a grant is no authority.
func authority(authorize envelope.Method, request envelope.Request) func(context.Context) string {
	return func(ctx context.Context) string {
		var asked wire.OperationLogLookupRequest
		if authorize.Handle == nil || json.Unmarshal(request.Body, &asked) != nil {
			return ""
		}
		body, err := json.Marshal(asked.Read)
		if err != nil {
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

// Lookup finds one retained read diagnostic. A call that carries no authority
// finds nothing.
func (s *Server) Lookup(ctx context.Context, in *computerv1.OperationLogLookupRequest) (*computerv1.OperationLogLookupResponse, error) {
	authorize, _ := ctx.Value(authorityKey{}).(func(context.Context) string)
	result, err := s.log.Lookup(ctx, service.LookupQuery{Writer: in.GetWriter(), Counters: in.GetDiagnostics(), RequestID: in.GetRequestId(),
		WorkspaceID: in.GetRead().GetWorkspaceId(), RelativePath: in.GetRead().GetRelativePath(), Authorize: authorize})
	if err != nil {
		return nil, err
	}
	out := &computerv1.OperationLogLookupResponse{Status: result.Status}
	if result.Status == service.Found {
		out.Stage, out.Reason = &result.Stage, &result.Reason
	}
	return out, nil
}
