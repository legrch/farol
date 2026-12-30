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

// Retain may refresh the view of a turn. A handle never changes recipients.
func (s *Service) Retain(_ context.Context, cmd RetainCommand) (*RetainResult, error) {
	if cmd.Live == nil {
		return nil, ErrHandleRefused
	}
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if held, exists := s.entries[cmd.Handle]; exists && held.binding != cmd.Binding {
		return nil, ErrHandleRefused
	}
	s.entries[cmd.Handle] = entry{binding: cmd.Binding, live: cmd.Live, beforeSend: cmd.BeforeSend, view: cmd.View}
	return &RetainResult{}, nil
}
