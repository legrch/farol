package check

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
)

// BeginCommand starts a check through the app the owner selected.
type BeginCommand struct {
	ID   string
	Kind check.Kind
	App  string
}

// BeginResult has what the page is to be given.
type BeginResult struct{ Message string }

// Begin records the check, and only then answers its message. A check that has
// not ended holds the next one back.
func (s *Service) Begin(ctx context.Context, cmd BeginCommand) (*BeginResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if s.held != "" || s.doubted || !cmd.Kind.Valid() || cmd.App == "" {
		return nil, ErrUnavailable
	}
	if err := s.parts.Ledger.Prepare(ctx, cmd.ID); err != nil {
		return nil, s.failed(err)
	}
	s.held, s.intended = cmd.ID, false
	return &BeginResult{Message: check.Message(cmd.Kind, cmd.App, cmd.ID)}, nil
}
