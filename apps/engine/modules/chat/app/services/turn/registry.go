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

// Registry binds the peer to the service that owns the live entries.
type Registry struct{ Turns *Service }

// entry is one retained turn: its conversation, the identity it was admitted with
// and what a successor inherits from it.
type entry struct {
	binding    turn.TurnBinding
	live       capability.LiveConversation
	beforeSend func(context.Context) error
	model      capability.CapturedModel
	view       *View
	phase      sendPhase
}

type sendPhase uint8

const (
	idle sendPhase = iota
	checking
	sending
)

// find returns the immutable conversation and binding. Only the gate may
// read or change the view and send phase.
func (s *Service) find(handle string) (*entry, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	held, ok := s.entries[handle]
	if !ok {
		return nil, ErrHandleRefused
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
