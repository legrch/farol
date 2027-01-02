package turn

import (
	"context"
	"testing"
)

func TestAnObservationReachesItsTurnWithItsTime(t *testing.T) {
	passesError(t, func(s *Service, ctx context.Context) error {
		return s.ObserveTurn(ctx, ObserveTurnCommand{
			Handle:         "handle",
			DeadlineMillis: 77,
		})
	}, []any{"observe", "handle", uint64(77)})
}
