package browser

import (
	"context"

	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// A poll that ended before it began was handed nothing.
var polling = invocation.Call[wire.BrowserNext, *chatv1.BrowserNextResult]{
	Response: "BrowserNextResult",
	Ended:    func(*wire.BrowserNext) error { return errUnavailable },
}

// Next hands out one command, or none when the deadline passed first.
func (s *Server) Next(ctx context.Context, in *chatv1.BrowserNext) (*chatv1.BrowserNextResult, error) {
	handed, err := s.page.FindNext(ctx, in.GetDeadlineMillis())
	if err != nil {
		return nil, errUnavailable
	}
	if handed == nil {
		return &chatv1.BrowserNextResult{}, nil
	}
	return &chatv1.BrowserNextResult{Command: &chatv1.BrowserCommand{
		CommandId: handed.ID,
		Kind:      handed.Kind,
		Body:      handed.Body,
	}}, nil
}
