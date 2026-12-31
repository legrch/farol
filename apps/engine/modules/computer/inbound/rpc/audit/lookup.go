package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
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
func under(authorize func(context.Context, *computerv1.ReadRequest) string, served invocation.Served) invocation.Served {
	return func(method rpc.Method) envelope.Method {
		looked := served(method)
		handle := looked.Handle
		looked.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			return handle(context.WithValue(ctx, authorityKey{}, authorize), request)
		}
		return looked
	}
}

// authority asks the authority that ctx carries for its binding of the read, each
// time the log wants to know. It is nil for a call that carries none.
func authority(ctx context.Context, read *computerv1.ReadRequest) func(context.Context) string {
	authorize, _ := ctx.Value(authorityKey{}).(func(context.Context, *computerv1.ReadRequest) string)
	if authorize == nil {
		return nil
	}
	return func(ctx context.Context) string { return authorize(ctx, read) }
}

// Lookup finds one retained read diagnostic. A call that carries no authority
// finds nothing.
func (s *Server) Lookup(ctx context.Context, in *computerv1.OperationLogLookupRequest) (*computerv1.OperationLogLookupResponse, error) {
	status, stage, reason, err := s.log.Lookup(ctx, audit.LookupQuery{Writer: in.GetWriter(), Counters: in.GetDiagnostics(), RequestID: in.GetRequestId(),
		WorkspaceID: in.GetRead().GetWorkspaceId(), RelativePath: in.GetRead().GetRelativePath()}, authority(ctx, in.GetRead()))
	if err != nil {
		return nil, err
	}
	out := &computerv1.OperationLogLookupResponse{Status: status}
	if status == audit.Found {
		out.Stage, out.Reason = &stage, &reason
	}
	return out, nil
}
