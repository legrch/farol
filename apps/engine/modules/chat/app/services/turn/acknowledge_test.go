package turn

import (
	"context"
	"testing"
)

func TestAnAcknowledgementReachesItsTurn(t *testing.T) {
	passes(t, func(s *Service, ctx context.Context) (*AcknowledgeResult, error) {
		return s.Acknowledge(ctx, AcknowledgeCommand{
			Handle:   "handle",
			ResultID: "result",
		})
	}, []any{"acknowledge", "handle", "result"}, &AcknowledgeResult{})
}
