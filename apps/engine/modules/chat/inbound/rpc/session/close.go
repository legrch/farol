package session

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

var closing = invocation.Call[wire.CoreFreshClose, *chatv1.SessionClosed]{
	Request: "CoreFreshClose", Response: "CoreFreshClosed", Ended: ended[wire.CoreFreshClose],
}

// Close drains the session of an admitted request.
func (s *Server) Close(ctx context.Context, _ *chatv1.SessionCloseRequest) (*chatv1.SessionClosed, error) {
	if _, err := s.owner.Close(ctx, app.CloseCommand{}); err != nil {
		return nil, err
	}
	return &chatv1.SessionClosed{Drained: true}, nil
}

// drained serves the close. It runs beside the other calls: the drain waits for
// owners that still need replies from the desktop. A request without an
// operation ID or with a body that the wire does not admit is not answered as
// an invalid one: the owner is told that it is malformed and refuses it by its
// own rule.
func drained(owner Owner) invocation.Served {
	served := closing.Effect(refusal).Beside()
	return func(method rpc.Method) envelope.Method {
		out := served(method)
		admitted := out.Handle
		out.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			if _, err := closing.Admit(request); err != nil || request.OperationID == "" {
				_, err := owner.Close(ctx, app.CloseCommand{Malformed: true})
				return refusal(err)
			}
			return admitted(ctx, request)
		}
		return out
	}
}
