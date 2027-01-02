package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestTheStateIsReadOfItsTurn(t *testing.T) {
	passes(t, func(s *Service, ctx context.Context) (*StateResult, error) {
		return s.State(ctx, StateQuery{Handle: "handle"})
	}, []any{"state", "handle"}, &StateResult{
		Binding: binding,
		State:   conversation.State{Phase: "queued"},
	})
}
