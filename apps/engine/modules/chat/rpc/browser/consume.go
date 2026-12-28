package browser

import (
	"context"

	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

var replying = invocation.Call[wire.BrowserReply, *chatv1.BrowserReplied]{
	Request: "BrowserReply", Response: "Empty",
	Ended: func(*wire.BrowserReply) error { return context.Canceled },
}

// Reply brings the reply to the command that the call names. A refused one has
// spent that command, or there was none.
func (s *Server) Reply(ctx context.Context, in *chatv1.BrowserReply) (*chatv1.BrowserReplied, error) {
	if invocation.Operation(ctx) != in.GetCommandId() {
		return nil, errRequest
	}
	if err := s.page.Complete(in.GetCommandId(), in.GetKind(), in.GetBody()); err != nil {
		return nil, errRefused
	}
	return &chatv1.BrowserReplied{}, nil
}

// spending makes a reply that cannot be read, or that answers another command than
// its call names, end the command its call names. Otherwise the turn would wait for
// an answer that the page believes it gave. The kit refuses such a body before it
// asks the method, so this looks at what it answered.
func spending(served invocation.Served, discard func(id string) bool) invocation.Served {
	return func(method rpc.Method) envelope.Method {
		reply := served(method)
		handle := reply.Handle
		reply.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			out, err := handle(ctx, request)
			// A call that has ended spends nothing.
			if err != nil || !invalid(out) || ctx.Err() != nil || !discard(request.OperationID) {
				return out, err
			}
			return refusal(errRefused)
		}
		return reply
	}
}

func invalid(out *envelope.Outcome) bool {
	refused, _ := envelope.InvalidRequest()
	return out.Status == refused.Status && out.Code == refused.Code
}
