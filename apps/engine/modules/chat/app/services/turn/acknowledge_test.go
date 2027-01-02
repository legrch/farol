package turn

import (
	"context"
	"testing"
)

func TestAnAcknowledgementReachesItsTurn(t *testing.T) {
	passesError(t, func(s *Service, ctx context.Context) error {
		return s.AcknowledgeTurn(ctx, AcknowledgeTurnCommand{
			Handle:   "handle",
			ResultID: "result",
		})
	}, []any{"acknowledge", "handle", "result"})
}
