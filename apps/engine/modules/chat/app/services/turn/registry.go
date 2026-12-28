package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

var (
	// ErrHandleRefused: no turn is retained under that handle.
	ErrHandleRefused = errors.New("chat_handle_refused")
	// ErrOperationRefused: the operation was spent before, or its caller had left.
	ErrOperationRefused = errors.New("chat_ingress_refused")
)

// entry is one retained turn: its conversation, the identity it was admitted with
// and what a successor inherits from it.
type entry struct {
	binding    turn.TurnBinding
	live       capability.LiveConversation
	beforeSend func(context.Context) error
	model      capability.CapturedModel
	view       any
}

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

type CountQuery struct{}

// CountResult counts the retained turns and the operations spent.
type CountResult struct{ Retained, Claimed int }

func (s *Service) Count(context.Context, CountQuery) (*CountResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	return &CountResult{Retained: len(s.entries), Claimed: s.used.Len()}, nil
}

// find copies an entry, so that its conversation is used without the gate.
func (s *Service) find(handle string) (entry, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	held, ok := s.entries[handle]
	if !ok {
		return entry{}, ErrHandleRefused
	}
	return held, nil
}

// claim spends the operation; the caller holds the gate. One ledger covers every
// kind of admission: a late or lost result cannot mint replacement work. An ID
// stays spent for the whole backend lifetime and no count ever refuses it.
func (s *Service) claim(ctx context.Context, operation string) error {
	if ctx == nil || ctx.Err() != nil || s.used.Claim(operation) != nil {
		return ErrOperationRefused
	}
	return nil
}
