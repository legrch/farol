package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestTheStateIsReadOfItsTurn(t *testing.T) {
	passes(t, func(s *Service, ctx context.Context) (*ReadTurnStateResult, error) {
		return s.ReadTurnState(ctx, ReadTurnStateQuery{Handle: "handle"})
	}, []any{"state", "handle"}, &ReadTurnStateResult{
		Binding: binding,
		State:   conversation.State{Phase: "queued"},
	})
}
