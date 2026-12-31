package read

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
)

// DiscardCommand gives one preview up before its Send.
type DiscardCommand struct{ ID string }

// DiscardResult reports the known discard.
type DiscardResult struct{}

// Discard takes the intent back and then forgets the task. A preview that was
// given to its Send is refused; one whose intent is not known to be taken back
// stays, and a later discard asks for it again.
func (s *Service) Discard(ctx context.Context, cmd DiscardCommand) (*DiscardResult, error) {
	held, err := s.parts.Previews.Take()
	if err != nil {
		return nil, err
	}
	defer func() { s.parts.Previews.Release(held) }()
	if held != nil && held.ID == cmd.ID {
		if held.Given {
			return nil, rules.ErrRefused
		}
		if err := s.discard(ctx, held); err != nil {
			return nil, err
		}
		held = nil
		return &DiscardResult{}, nil
	}
	s.forget(ctx, cmd.ID)
	return &DiscardResult{}, nil
}
