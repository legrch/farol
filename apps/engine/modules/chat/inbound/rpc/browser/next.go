package browser

import (
	"context"

	"github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

// A poll that ended before it began was handed nothing.
var polling = invocation.Call[wire.BrowserNext, *chat.BrowserNextResult]{
	Response: "BrowserNextResult",
	Ended:    func(*wire.BrowserNext) error { return errUnavailable },
}

// Next hands out one command, or none when the deadline passed first.
func (s *Server) Next(ctx context.Context, in *chat.BrowserNext) (*chat.BrowserNextResult, error) {
	handed, err := s.page.FindNext(ctx, in.GetDeadlineMillis())
	if err != nil {
		return nil, errUnavailable
	}
	if handed == nil {
		return &chat.BrowserNextResult{}, nil
	}
	return &chat.BrowserNextResult{Command: &chat.BrowserCommand{
		CommandId: handed.ID,
		Kind:      handed.Kind,
		Body:      handed.Body,
	}}, nil
}
