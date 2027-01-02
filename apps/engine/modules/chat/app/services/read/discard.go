package read

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// DiscardCommand gives one preview up before its Send.
type DiscardCommand struct {
	ID string
}

// DiscardResult says what may follow a known answer.
type DiscardResult struct {
	ID   string
	Next string
	Code string
}

// Discard takes the intent back and then forgets the task. A busy slot and a
// withdrawal that was not confirmed may be asked about again: the intent's owner
// withdraws it once and answers every later question from what it knows.
func (s *Service) Discard(ctx context.Context, cmd DiscardCommand) (*DiscardResult, error) {
	held, err := s.parts.Previews.FindAndHold()
	if err == domain.ErrPreviewBusy {
		return &DiscardResult{
			ID:   cmd.ID,
			Next: "again",
			Code: domain.ErrPreviewBusy.Code(),
		}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { s.parts.Previews.Release(held) }()
	if held != nil && held.ID == cmd.ID {
		if held.Given {
			return &DiscardResult{
				ID:   cmd.ID,
				Next: "blocked",
				Code: domain.ErrConversationRefused.Code(),
			}, nil
		}
		if err := s.discard(ctx, held); err != nil {
			return &DiscardResult{
				ID:   cmd.ID,
				Next: "again",
				Code: domain.ErrReadReview.Code(),
			}, nil
		}
		held = nil
		return &DiscardResult{
			ID:   cmd.ID,
			Next: "discarded",
		}, nil
	}
	s.forget(ctx, cmd.ID)
	return &DiscardResult{
		ID:   cmd.ID,
		Next: "discarded",
	}, nil
}
