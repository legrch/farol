package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// EventsQuery asks for the frames of a retained turn that follow After.
type EventsQuery struct {
	Handle string
	After  uint64
}

type EventsResult struct{ Frames []stream.Frame }

func (s *Service) Events(ctx context.Context, query EventsQuery) (*EventsResult, error) {
	held, err := s.find(query.Handle)
	if err != nil {
		return nil, err
	}
	frames, err := held.live.Events(ctx, query.After)
	if err != nil {
		return nil, err
	}
	return &EventsResult{Frames: frames}, nil
}
