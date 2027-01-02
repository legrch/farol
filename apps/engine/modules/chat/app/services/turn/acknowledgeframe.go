package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
)

// AcknowledgeFrameCommand says that the one frame of Sequence was taken, and
// none before it.
type AcknowledgeFrameCommand struct {
	Handle   string
	Sequence uint64
}

type AcknowledgeFrameResult struct {
	Status stream.AckStatus
}

func (s *Service) AcknowledgeFrame(ctx context.Context, cmd AcknowledgeFrameCommand) (*AcknowledgeFrameResult, error) {
	status, err := s.parts.Turns.AcknowledgeFrame(ctx, cmd.Handle, cmd.Sequence)
	if err != nil {
		return nil, err
	}
	return &AcknowledgeFrameResult{Status: status}, nil
}
