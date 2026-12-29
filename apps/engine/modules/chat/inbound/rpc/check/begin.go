package check

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var beginning = invocation.Call[wire.ChatCheckBegin, *chatv1.CheckBegun]{
	Request: "ChatCheckBegin", Response: "ChatCheckBegun", Ended: left[wire.ChatCheckBegin],
}

// Begin records the check and gives its message.
func (s *Server) Begin(ctx context.Context, in *chatv1.CheckBegin) (*chatv1.CheckBegun, error) {
	answer, err := s.checks.Begin(ctx, service.BeginCommand{ID: in.GetOperationId(), Kind: check.Kind(in.GetTest()), App: in.GetAppName(), Unread: in.GetUnread()})
	if err != nil {
		return nil, err
	}
	return &chatv1.CheckBegun{Prompt: answer.Message, AppName: answer.App}, nil
}
