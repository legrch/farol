package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// RetainCommand is a turn that was admitted outside this service. BeforeSend, if
// any, runs ahead of its every Send here. View is what Get then answers.
type RetainCommand struct {
	Handle     string
	Binding    turn.TurnBinding
	Live       capability.LiveConversation
	BeforeSend func(context.Context) error
	View       any
}

type RetainResult struct{}

// Retain makes the turn reachable, whatever came of the caller. It refuses only a
// command without a conversation. The caller mints the handle before its
// admission, so that no admitted turn is ever left without one.
func (s *Service) Retain(_ context.Context, cmd RetainCommand) (*RetainResult, error) {
	if cmd.Live == nil {
		return nil, ErrHandleRefused
	}
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.entries[cmd.Handle] = entry{binding: cmd.Binding, live: cmd.Live, beforeSend: cmd.BeforeSend, view: cmd.View}
	return &RetainResult{}, nil
}
