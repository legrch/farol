package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// ReadEventsQuery asks for the frames of a retained turn that follow After.
type ReadEventsQuery struct {
	Handle string
	After  uint64
}

type ReadEventsResult struct {
	Frames []stream.Frame
}

func (s *Service) ReadEvents(ctx context.Context, q ReadEventsQuery) (*ReadEventsResult, error) {
	frames, err := s.parts.Turns.ReadEvents(ctx, capabilityport.ReadEventsParams{
		Handle: q.Handle,
		After:  q.After,
	})
	if err != nil {
		return nil, err
	}
	return &ReadEventsResult{Frames: frames}, nil
}
