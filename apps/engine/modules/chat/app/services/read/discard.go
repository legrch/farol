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
	held, err := s.take()
	if err != nil {
		return nil, err
	}
	defer func() { s.release(held) }()
	if held != nil && held.id == cmd.ID {
		if held.given {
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

func (s *Service) discard(ctx context.Context, held *preview) error {
	if err := s.withdraw(ctx, held); err != nil {
		return err
	}
	s.forget(ctx, held.id)
	return nil
}

// forget lets the task go. It has no copy and no record, so nothing is owed: one
// that was not let go is over after its ten minutes.
func (s *Service) forget(ctx context.Context, id string) {
	_ = s.parts.Tasks.Forget(ctx, id)
}
