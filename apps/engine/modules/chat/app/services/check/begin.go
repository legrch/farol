package check

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/check"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

// BeginCommand starts a check. App is the app that the owner is shown as chosen,
// empty where the window shows none.
type BeginCommand struct {
	ID     string
	Kind   check.Kind
	App    string
	Unread bool
}

// BeginResult has what the page is to be given and the app it is to pick.
type BeginResult struct{ Message, App string }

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
	if s.held != "" || s.doubted || !cmd.Kind.Valid() {
		return nil, ErrUnavailable
	}
	if cmd.Unread {
		return nil, ErrUnread
	}
	over, err := s.parts.Connections.Current(ctx)
	if err != nil {
		return nil, err
	}
	if cmd.App != "" && over.App != cmd.App {
		return nil, ErrChanged
	}
	previous, found, err := s.parts.Ledger.Shared(ctx)
	if err != nil {
		return nil, ErrUnavailable
	}
	if found && previous.Phase == operation.Retained {
		return nil, ErrUnread
	}
	if err := s.parts.Ledger.Prepare(ctx, cmd.ID); err != nil {
		return nil, s.failed(err)
	}
	s.held, s.over, s.intended = cmd.ID, over, false
	s.intentCause = ""
	return &BeginResult{Message: check.Message(cmd.Kind, over.App, cmd.ID), App: over.App}, nil
}
