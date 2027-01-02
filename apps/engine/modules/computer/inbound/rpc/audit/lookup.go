package audit

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

var looking = invocation.Call[wire.OperationLogLookupRequest, *computerv1.OperationLogLookupResponse]{
	Response: "OperationLogLookupResponse",
}

type peerKey struct{}

type peer struct {
	client    identity.Client
	authorize func(context.Context, *computerv1.ReadRequest) string
}

// The server is shared. Each socket binds its own client and path authority
// outside the request body, before the writer keeps the connection context.
func under(slot peer, served invocation.Served) invocation.Served {
	return func(method rpc.Method) envelope.Method {
		bound := served(method)
		handle := bound.Handle
		bound.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			return handle(context.WithValue(ctx, peerKey{}, slot), request)
		}
		return bound
	}
}

func attached(ctx context.Context) peer {
	slot, _ := ctx.Value(peerKey{}).(peer)
	return slot
}

// Lookup finds one retained read diagnostic. A call that carries no authority
// finds nothing.
func (s *Server) Lookup(ctx context.Context, in *computerv1.OperationLogLookupRequest) (*computerv1.OperationLogLookupResponse, error) {
	slot := attached(ctx)
	var authorize func(context.Context) string
	if slot.authorize != nil {
		authorize = func(ctx context.Context) string {
			return slot.authorize(ctx, in.GetRead())
		}
	}
	status, stage, reason, err := s.log.Lookup(ctx, audit.LookupQuery{
		Client:       slot.client,
		Writer:       in.GetWriter(),
		Counters:     in.GetDiagnostics(),
		RequestID:    in.GetRequestId(),
		WorkspaceID:  in.GetRead().GetWorkspaceId(),
		RelativePath: in.GetRead().GetRelativePath(),
	}, authorize)
	if err != nil {
		return nil, err
	}
	out := &computerv1.OperationLogLookupResponse{Status: status}
	if status == audit.Found {
		out.Stage, out.Reason = &stage, &reason
	}
	return out, nil
}
