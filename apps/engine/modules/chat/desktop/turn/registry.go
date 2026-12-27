package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var (
	errHandleRefused  = errors.New("chat_handle_refused")
	errIngressRefused = errors.New("chat_ingress_refused")
)

// Handle is one retained conversation turn: the opaque contract handle, the
// identity it was admitted with and what a successor inherits from it. A value
// is a copy of the registry entry.
type Handle struct {
	ID           string
	Binding      conversation.Binding
	Conversation *conversation.Handle
	beforeSend   func(context.Context) error
	model        capability.CapturedModel
}

// Send dispatches the turn once. A retained pre-send check refuses first. After
// client.ErrNotHandedOut the message was not sent.
func (h Handle) Send(ctx context.Context, deadline uint64) error {
	if h.beforeSend != nil {
		if err := h.beforeSend(ctx); err != nil {
			return err
		}
	}
	err := h.Conversation.Send(ctx, deadline)
	if unavailable(err) {
		return client.ErrNotHandedOut
	}
	return err
}

// Wire is the handle as the desktop sees it.
func (h Handle) Wire() wire.ChatHandle {
	return wire.ChatHandle{HandleId: h.ID, Binding: wireBinding(h.Binding)}
}

// Get looks up a retained handle.
func (s *Ingress) Get(id string) (Handle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.handles[id]
	if !ok {
		return Handle{}, errHandleRefused
	}
	return h, nil
}

// Retain registers a turn admitted outside this adapter. The insert is one
// critical section, and beforeSend runs ahead of every Send through the handle.
// The caller mints id before its admission, so no admitted turn is ever left
// without one.
func (s *Ingress) Retain(id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) Handle {
	h := Handle{ID: id, Binding: binding, Conversation: live, beforeSend: beforeSend}
	s.mu.Lock()
	s.handles[id] = h
	s.mu.Unlock()
	return h
}

// Caller holds mu. The same operation ledger covers ordinary and authorized
// creation; a late or lost admission result cannot mint replacement work. An ID
// stays claimed for the whole backend lifetime and no count ever refuses it.
func (s *Ingress) claim(ctx context.Context, operation string) error {
	if ctx == nil || !envelope.ValidID(operation) || ctx.Err() != nil || s.used.Claim(operation) != nil {
		return errIngressRefused
	}
	return nil
}
