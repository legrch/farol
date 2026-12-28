// Package turn is the Chat desktop adapter of live conversation turns: it parses,
// calls the application service that owns them and maps its answers. It keeps no
// turn itself.
package turn

import (
	"errors"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var errIngressInvalid = errors.New("chat_ingress_invalid")

// Ingress binds a trusted inherited desktop pipe to the one owner of the live
// turns, and that owner's registry to the Chat contract.
type Ingress struct {
	facade *conversation.Facade
	peer   wire.Context
	owner  string
	turns  *turnsvc.Service
	shared *conversation.Turns
}

// Config is chosen by composition. Facade and Turns are over one Chat owner, and
// Turns binds what it admits to the same Peer and Owner.
type Config struct {
	Facade *conversation.Facade
	Peer   wire.Context
	Owner  string
	Turns  *turnsvc.Service
}

func New(c Config) (*Ingress, error) {
	if c.Facade == nil || envelope.ValidateValue("Context", c.Peer) != nil || !envelope.ValidID(c.Owner) || c.Turns == nil {
		return nil, errIngressInvalid
	}
	return &Ingress{facade: c.Facade, peer: c.Peer, owner: c.Owner, turns: c.Turns, shared: conversation.NewTurns(c.Facade, c.Turns)}, nil
}

// Peer is the desktop context every reply of this ingress carries. Peer, Owner
// and Facade of an absent ingress are zero, which no composition accepts.
func (s *Ingress) Peer() wire.Context {
	if s == nil {
		return wire.Context{}
	}
	return s.peer
}

// Owner is the owner identity every admitted conversation is bound to.
func (s *Ingress) Owner() string {
	if s == nil {
		return ""
	}
	return s.owner
}

// Facade is the Chat contract the handles belong to. Another join over the same
// conversations must use this one, for a promotion refuses an intent of another.
// Whether a turn may be followed is decided by the owner of the conversations.
func (s *Ingress) Facade() *conversation.Facade {
	if s == nil {
		return nil
	}
	return s.facade
}

// Methods is the conversation method set.
func (s *Ingress) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.conversation.start":      {Handle: s.serveStart},
		"chat.conversation.create":     {Handle: s.serveCreate},
		"chat.conversation.observe":    {Concurrent: true, Handle: s.serveObserve},
		"chat.conversation.state":      {Handle: s.serveState},
		"chat.conversation.result":     {Handle: s.serveResult},
		"chat.conversation.events":     {Handle: s.serveEvents},
		"chat.conversation.result.ack": {Handle: s.serveResultAck},
		"chat.conversation.frame.ack":  {Handle: s.serveFrameAck},
	}
}
