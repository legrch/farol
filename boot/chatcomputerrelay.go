package boot

import (
	"reflect"
	"sync"

	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	relaysvc "github.com/legrch/farol/modules/computer/app/services/relay"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	relaydesktop "github.com/legrch/farol/modules/computer/desktop/relay"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	relaypeer "github.com/legrch/farol/modules/computer/infra/peer/relay"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/transport/desktop"
)

// ChatComputerIngress is the desktop adapter of the one existing Chat/Computer
// join. The join owns neither an executor nor a queue.
type ChatComputerIngress struct{ *relaydesktop.Adapter }

func NewChatComputerIngress(chat *ChatIngress, computer *ComputerIngress) (*ChatComputerIngress, error) {
	return newChatComputerIngress(chat, computer, computerport.RelayMutations{})
}

// NewChatComputerMutationIngress binds already qualified concrete owners. It
// does not open/create storage, migrate an old TS writer, or add write approval.
// Runtime activation requires the exclusive handoff independently of this join.
func NewChatComputerMutationIngress(chat *ChatIngress, computer *ComputerIngress, journal *mutationrepo.Repository, native *filesystem.Mutable) (*ChatComputerIngress, error) {
	if journal == nil || native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return chatComputerMutationIngress(chat, computer, computerMutationDependencies{repository: journal, native: native, digester: filesystem.Digester{}})
}

func chatComputerMutationIngress(chat *ChatIngress, computer *ComputerIngress, d computerMutationDependencies) (*ChatComputerIngress, error) {
	if d.repository == nil || d.native == nil || d.digester == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return newChatComputerIngress(chat, computer, computerport.RelayMutations{Repository: d.repository, Native: d.native, Digester: d.digester})
}

// newChatComputerIngress builds the relay over the Chat turn registry and
// serves it to the Chat host.
func newChatComputerIngress(chat *ChatIngress, computer *ComputerIngress, mutations computerport.RelayMutations) (*ChatComputerIngress, error) {
	if chat == nil || computer == nil || chat.Facade() == nil || chat.Peer() != computer.peer || chat.Owner() != computer.ownerID {
		return nil, workspacect.StoreUnavailable()
	}
	// Trusted composition shares the same facade before the first read admission.
	// Promotion and subsequent Follow must retain the original facade identity.
	if err := computer.shareChat(chat); err != nil {
		return nil, err
	}
	turns := relaypeer.New(func(id string) (conversation.Binding, *conversation.Handle, error) {
		h, err := chat.Get(id)
		return h.Binding, h.Conversation, err
	}, workspacect.StoreUnavailable)
	owner, err := computer.relayOwner(turns, mutations)
	if err != nil {
		return nil, err
	}
	return &ChatComputerIngress{relaydesktop.New(owner, chat.Peer())}, nil
}

// relayOwner builds the relay owner over the root's gates, claim set and Store.
func (s *ComputerIngress) relayOwner(turns computerport.RelayChat, mutations computerport.RelayMutations) (*relaysvc.Service, error) {
	return relaysvc.New(relaysvc.Dependencies{Table: &sync.Mutex{}, Effects: &s.effects, State: &s.mu, Root: publication.Borrow(s.root),
		Claim: s.claim, Store: heldStore(s), Identity: s.publicationIdentity, Clock: s.publicationClock(),
		Narrow: intentsvc.Policy, Same: reflect.DeepEqual, NewID: desktop.NewID, ValidID: desktop.ValidID, Unavailable: workspacect.StoreUnavailable,
		Invalid: mutationInvalid, Chat: turns, Routes: s.relayRoute, Mutations: mutations})
}
