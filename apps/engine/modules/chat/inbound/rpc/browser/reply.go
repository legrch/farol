package browser

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

var replying = invocation.Call[wire.BrowserReply, *chatv1.BrowserReplied]{
	Response: "Empty",
}

// Reply brings the reply to the command that the call names. A refused one has
// spent that command, or there was none.
func (s *Server) Reply(ctx context.Context, in *chatv1.BrowserReply) (*chatv1.BrowserReplied, error) {
	if invocation.Operation(ctx) != in.GetCommandId() {
		return nil, errRequest
	}
	if err := s.page.Complete(clientport.CompleteParams{
		ID:   in.GetCommandId(),
		Kind: in.GetKind(),
		Body: in.GetBody(),
	}); err != nil {
		return nil, errRefused
	}
	return &chatv1.BrowserReplied{}, nil
}

// spending makes a reply that cannot be read, or that answers another command than
// its call names, end the command its call names. Otherwise the turn would wait for
// an answer that the page believes it gave.
func spending(discard func(id string) bool) func(context.Context, envelope.Request) (*envelope.Outcome, error) {
	return func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		// A call that has ended spends nothing.
		if ctx.Err() != nil || !discard(request.OperationID) {
			return nil, nil
		}
		return refusal(errRefused)
	}
}
