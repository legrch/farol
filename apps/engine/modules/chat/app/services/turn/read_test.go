package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestAResultIsReadOfItsTurn(t *testing.T) {
	passes(t, func(s *Service, ctx context.Context) (*ReadTurnResult, error) {
		return s.ReadTurn(ctx, ReadTurnQuery{Handle: "handle"})
	}, []any{"read", "handle"}, &ReadTurnResult{
		Binding: binding,
		Result:  conversation.Result{ResultID: "result"},
	})
}
