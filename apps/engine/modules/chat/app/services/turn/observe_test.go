package turn

import (
	"context"
	"testing"
)

func TestAnObservationReachesItsTurnWithItsTime(t *testing.T) {
	passes(t, func(s *Service, ctx context.Context) (*ObserveResult, error) {
		return s.Observe(ctx, ObserveCommand{
			Handle:         "handle",
			DeadlineMillis: 77,
		})
	}, []any{"observe", "handle", uint64(77)}, &ObserveResult{})
}
