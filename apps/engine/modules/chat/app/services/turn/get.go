package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// GetQuery names a retained turn. View makes what a contract publishes of its
// conversation; it runs under the gate and must only build a value.
type GetQuery struct {
	Handle string
	View   func(capability.LiveConversation) any
}

// GetResult has the turn's one view. A consumer may hold on to it and compare it:
// it changes only when another conversation is retained under the handle.
type GetResult struct {
	Binding turn.TurnBinding
	View    any
}

func (s *Service) Get(_ context.Context, query GetQuery) (*GetResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	held, ok := s.entries[query.Handle]
	if !ok {
		return nil, ErrHandleRefused
	}
	if held.view == nil && query.View != nil {
		held.view = query.View(held.live)
		s.entries[query.Handle] = held
	}
	return &GetResult{Binding: held.binding, View: held.view}, nil
}
