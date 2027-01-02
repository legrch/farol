package turn

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

func TestTheFramesAreReadAfterTheOneNamed(t *testing.T) {
	passes(t, func(s *Service, ctx context.Context) (*ReadEventsResult, error) {
		return s.ReadEvents(ctx, ReadEventsQuery{
			Handle: "handle",
			After:  7,
		})
	}, []any{"events", "handle", uint64(7)}, &ReadEventsResult{Frames: []stream.Frame{{Sequence: 8}}})
}
