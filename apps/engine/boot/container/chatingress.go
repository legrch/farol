package container

import (
	"sync"

	approvalcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	consentcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	selectioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	turncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/turn"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	identityclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/identity"
	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/intent"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

// ChatIngress is one Chat owner's live turns as composition reaches them: their
// one owner, the service over it and the published turns over it. Peer, Owner and
// Facade are what they were built with.
type ChatIngress struct {
	*conversationpeer.Turns
	peer    wire.Context
	owner   string
	Facade  *conversationpeer.Server
	Live    *turncap.Capability
	Service *turnsvc.Service
}

// Peer is the desktop context of these turns. Task's lifetime asks it.
func (c *ChatIngress) Peer() wire.Context { return c.peer }

// Owner is the identity every admitted conversation is bound to.
func (c *ChatIngress) Owner() string { return c.owner }

// NewChatIngress builds the published facade and the owner of the live turns over
// the same lifecycle, so that the handles of one belong to the other, and the
// service over that owner.
func NewChatIngress(chat *lifecyclecap.Capability, peer wire.Context, holder string) (*ChatIngress, error) {
	live, err := turncap.New(turncap.Deps{
		Conversations:     chat,
		ProfileID:         peer.ProfileId,
		BackendGeneration: peer.BackendGeneration,
		OwnerID:           holder,
		Resolver:          selectioncap.New(),
		Owners:            approvalcap.Owners{Gate: func() owner.Gate { return &sync.Mutex{} }},
		Consent:           consentcap.New(modelclient.Client{}),
		Clock:             systemclock.System{},
		IDs:               identityclient.New(envelope.NewID),
		Gate:              &sync.Mutex{},
		Pages:             &sync.Mutex{},
	})
	if err != nil {
		return nil, err
	}
	turns, err := turnsvc.New(turnsvc.Deps{Turns: live})
	if err != nil {
		return nil, err
	}
	facade := conversationpeer.New(chat)
	return &ChatIngress{
		Turns:   conversationpeer.NewTurns(live),
		peer:    peer,
		owner:   holder,
		Facade:  facade,
		Live:    live,
		Service: turns,
	}, nil
}

// IntentChat is one Chat facade as the read intents promote into it.
func IntentChat(facade *conversationpeer.Server, retain intentpeer.Retain) *intentpeer.Client {
	return intentpeer.New(facade, retain, func() conversationpeer.AccountGate { return &sync.Mutex{} })
}

// ShareChat installs the one Chat facade and turn registry the read intents
// promote into, before the first read admission: promotion and subsequent Follow
// must retain the original facade identity.
func ShareChat(chat *ChatIngress, held accessrepo.Root, intents *intentsvc.Service) error {
	peer := chat.Peer()
	host := intentsvc.ChatHost{
		ProfileID:         peer.ProfileId,
		BackendGeneration: peer.BackendGeneration,
		Owner:             chat.Owner(),
	}
	return intentsvc.Share(intents, IntentChat(chat.Facade, intentpeer.Register(chat)), host, held.Identity())
}
