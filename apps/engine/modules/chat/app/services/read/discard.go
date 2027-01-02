package read

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// DiscardPreviewCommand gives one preview up before its Send.
type DiscardPreviewCommand struct {
	ID string
}

// DiscardPreviewResult says what may follow a known answer.
type DiscardPreviewResult struct {
	ID   string
	Next string
	Code string
}

// DiscardPreview takes the intent back and then forgets the task. A busy slot and a
// withdrawal that was not confirmed may be asked about again: the intent's owner
// withdraws it once and answers every later question from what it knows.
func (s *Service) DiscardPreview(ctx context.Context, cmd DiscardPreviewCommand) (*DiscardPreviewResult, error) {
	held, err := s.parts.Previews.FindAndHold()
	if err == domain.ErrPreviewBusy {
		return &DiscardPreviewResult{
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
			return &DiscardPreviewResult{
				ID:   cmd.ID,
				Next: "blocked",
				Code: domain.ErrConversationRefused.Code(),
			}, nil
		}
		if err := s.discard(ctx, held); err != nil {
			return &DiscardPreviewResult{
				ID:   cmd.ID,
				Next: "again",
				Code: domain.ErrReadReview.Code(),
			}, nil
		}
		held = nil
		return &DiscardPreviewResult{
			ID:   cmd.ID,
			Next: "discarded",
		}, nil
	}
	s.forget(ctx, cmd.ID)
	return &DiscardPreviewResult{
		ID:   cmd.ID,
		Next: "discarded",
	}, nil
}
