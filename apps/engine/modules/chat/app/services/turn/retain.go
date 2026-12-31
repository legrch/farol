package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// RetainCommand names one handle and the identity its conversation was admitted
// with.
type RetainCommand struct {
	Handle  string
	Binding turn.TurnBinding
}

type RetainResult struct{}

// Retain binds an externally admitted conversation and its guard to one handle.
// A handle never changes recipients or loses its owner during a live send.
func (r retaining) Retain(_ context.Context, cmd RetainCommand) (*RetainResult, error) {
	if r.live == nil {
		return nil, ErrHandleRefused
	}
	if original, ok := r.live.Admission(); !ok || original != cmd.Binding {
		return nil, ErrHandleRefused
	}
	s := r.s
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if held := s.entries[cmd.Handle]; held != nil && (held.binding != cmd.Binding || held.phase == sending) {
		return nil, ErrHandleRefused
	}
	s.entries[cmd.Handle] = &entry{binding: cmd.Binding, live: r.live, beforeSend: r.beforeSend}
	return &RetainResult{}, nil
}

// retaining is Retain for one conversation and the check of its every Send. Both
// are live objects of one call, never fields of a command.
type retaining struct {
	s          *Service
	live       capability.LiveConversation
	beforeSend func(context.Context) error
}

// For binds what Retain keeps to s.
func For(s *Service, live capability.LiveConversation, beforeSend func(context.Context) error) retaining {
	return retaining{s: s, live: live, beforeSend: beforeSend}
}
