// Package turn is the Chat desktop adapter of live conversation turns. It owns
// the handle registry, so it serves every chat.conversation method over an
// admitted handle and, through Caller, the chat.caller methods of the external
// tool round on such a handle: it parses, calls the Chat contracts and
// application and maps their answers.
package turn

import (
	"errors"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/app/services/start"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

var errIngressInvalid = errors.New("chat_ingress_invalid")

// Ingress binds a trusted inherited desktop pipe to the existing Chat owner.
// Its map contains opaque facade handles only: no queue, output, retry policy,
// admission restoration, provider state or independent task engine.
type Ingress struct {
	mu      sync.Mutex
	facade  *conversation.Facade
	peer    wire.Context
	owner   string
	handles map[string]Handle
	// used holds every operation ID claimed in this backend lifetime. Nothing
	// is evicted and there is no count bound; Ingress.mu serialises it.
	used    *fence.Fence
	starts  *start.Service
	consent capability.ConversationConsent
	clock   client.AccountClock
	// Account owners whose one revoke attempt is spent. All successor handles
	// share one account owner, so one attempt covers them all. An entry exists
	// only after a revoke through an admitted handle: a refused start leaves none.
	revoked map[client.AccountOwner]bool
}

// Config is chosen by composition. Consent guards the Send of every
// conversation an approval admits; Clock is the account clock of every start.
type Config struct {
	Facade  *conversation.Facade
	Peer    wire.Context
	Owner   string
	Starts  *start.Service
	Consent capability.ConversationConsent
	Clock   client.AccountClock
}

func New(c Config) (*Ingress, error) {
	if c.Facade == nil || desktop.ValidateValue("Context", c.Peer) != nil || !desktop.ValidID(c.Owner) || c.Starts == nil || c.Consent == nil || c.Clock == nil {
		return nil, errIngressInvalid
	}
	return &Ingress{facade: c.Facade, peer: c.Peer, owner: c.Owner, starts: c.Starts, consent: c.Consent, clock: c.Clock, handles: make(map[string]Handle), used: fence.New(), revoked: make(map[client.AccountOwner]bool)}, nil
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
// conversations must use this one so that promotion and Follow keep its
// identity.
func (s *Ingress) Facade() *conversation.Facade {
	if s == nil {
		return nil
	}
	return s.facade
}

// Methods is the conversation method set.
func (s *Ingress) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"chat.conversation.start":          {Handle: s.serveStart},
		"chat.conversation.account.revoke": {Handle: s.serveRevoke},
		"chat.conversation.create":         {Handle: s.serveCreate},
		"chat.conversation.prepare":        {Concurrent: true, Handle: s.servePrepare},
		"chat.conversation.send":           {Concurrent: true, Handle: s.serveSend},
		"chat.conversation.observe":        {Concurrent: true, Handle: s.serveObserve},
		"chat.conversation.state":          {Handle: s.serveState},
		"chat.conversation.submission":     {Handle: s.serveSubmission},
		"chat.conversation.result":         {Handle: s.serveResult},
		"chat.conversation.events":         {Handle: s.serveEvents},
		"chat.conversation.result.ack":     {Handle: s.serveResultAck},
		"chat.conversation.frame.ack":      {Handle: s.serveFrameAck},
		"chat.conversation.cancel":         {Concurrent: true, Handle: s.serveCancel},
		"chat.conversation.resume":         {Concurrent: true, Handle: s.serveResume},
	}
}
