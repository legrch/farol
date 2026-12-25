package check

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
)

// BeginCommand starts a check through the app that the page is to pick. Without
// one App is a name that no app has, so that the cause is still named.
type BeginCommand struct {
	ID   string
	Kind check.Kind
	App  string
}

// BeginResult has what the page is to be given.
type BeginResult struct{ Message string }

// Begin records the check, and only then answers its message. A check that has
// not ended holds the next one back. A connection that cannot carry the check
// refuses it with its first cause before anything is recorded, so the same check
// may begin later.
func (s *Service) Begin(ctx context.Context, cmd BeginCommand) (*BeginResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if s.held != "" || s.doubted || !cmd.Kind.Valid() || cmd.App == "" {
		return nil, ErrUnavailable
	}
	over, err := s.parts.Connections.Current(ctx)
	if err != nil {
		return nil, err
	}
	if over.App != cmd.App {
		return nil, ErrChanged
	}
	if err := s.parts.Ledger.Prepare(ctx, cmd.ID); err != nil {
		return nil, s.failed(err)
	}
	s.held, s.over, s.intended = cmd.ID, over, false
	return &BeginResult{Message: check.Message(cmd.Kind, cmd.App, cmd.ID)}, nil
}
