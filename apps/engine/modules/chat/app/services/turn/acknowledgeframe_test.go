package turn

import (
	"context"
	"testing"
)

func TestAFrameAcknowledgementReachesItsTurn(t *testing.T) {
	passes(t, func(s *Service, ctx context.Context) (*AcknowledgeFrameResult, error) {
		return s.AcknowledgeFrame(ctx, AcknowledgeFrameCommand{
			Handle:   "handle",
			Sequence: 3,
		})
	}, []any{"frame", "handle", uint64(3)}, &AcknowledgeFrameResult{Status: "taken"})
}
