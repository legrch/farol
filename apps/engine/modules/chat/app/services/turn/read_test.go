package turn

import (
	"context"
	"testing"

	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func TestAResultIsReadOfItsTurn(t *testing.T) {
	passes(t, func(s *Service, ctx context.Context) (*ReadResult, error) {
		return s.Read(ctx, ReadQuery{Handle: "handle"})
	}, []any{"read", "handle"}, &ReadResult{Binding: binding, Result: domainconversation.Result{ResultID: "result"}})
}
