package read

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// DiscardCommand gives one preview up before its Send.
type DiscardCommand struct{ ID string }

// DiscardResult says what may follow a known answer.
type DiscardResult struct {
	ID, Next, Code string
}

// Discard takes the intent back and then forgets the task. Only a busy slot
// proves that a later click may try again. An uncertain withdrawal stays unknown.
func (s *Service) Discard(ctx context.Context, cmd DiscardCommand) (*DiscardResult, error) {
	held, err := s.parts.Previews.Take()
	if err == domain.ErrPreviewBusy {
		return &DiscardResult{ID: cmd.ID, Next: "again", Code: domain.ErrPreviewBusy.Code()}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { s.parts.Previews.Release(held) }()
	if held != nil && held.ID == cmd.ID {
		if held.Given {
			return &DiscardResult{ID: cmd.ID, Next: "blocked", Code: domain.ErrConversationRefused.Code()}, nil
		}
		if err := s.discard(ctx, held); err != nil {
			return nil, err
		}
		held = nil
		return &DiscardResult{ID: cmd.ID, Next: "discarded"}, nil
	}
	s.forget(ctx, cmd.ID)
	return &DiscardResult{ID: cmd.ID, Next: "discarded"}, nil
}
