package container

import (
	"context"
	"log"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/continuity"
	handoffcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	historycap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/history"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	turncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	conversationapi "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/clock"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/exchange"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/conversation"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	sessionrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	computerlaunch "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
)

// chatOwners are the owners of Chat.
type chatOwners struct {
	browser          *exchange.Client
	conversations    *ChatIngress
	results          *result.Repo
	records          *lifecyclerepo.Repo
	lifecycle        *lifecycle.Capability
	handoffRepo      *handoffrepo.Repo
	historyOrigin    *handoffcap.Origin
	retirement       *retirement.Service
	session          *session.Service
	historyAuthority *historycap.Capability
	history          *history.Service
	retiredArchive   *archive.Service
	tabs             *registry.Service
	operations       *operation.Service
	savedChat        *conversation.Service
	prepared         *task.Service
	reads            *read.Service
	contexts         *continuity.Capability
}

// chat is Chat's owners.
func (r *container) chat() *chatOwners {
	return &r.chats
}

// ChatIngress is one Chat owner's live turns as composition reaches them: their
// one owner, the service over it and the published turns over it. Peer, Owner and
// Facade are what they were built with.
type ChatIngress struct {
	*conversationapi.Turns
	peer    wire.Context
	owner   string
	Facade  *conversationapi.Server
	Live    *turncap.Capability
	Service *turn.Service
}

func newChat(lifetime context.Context, r *container, stores *storageArea) *chatArea {
	return &chatArea{
		lifetime: lifetime,
		launch:   stores.launch,
		peer:     stores.peer(),
		scope: journal.Scope{
			ProfileID:         stores.launch.Profile.ProfileID,
			BackendGeneration: stores.generation,
		},
		stores:  stores,
		owned:   stores.owned,
		drain:   r.ending().Session,
		freeze:  r.ending().Retire,
		release: r.ending().Handoff,
	}
}

// chatArea wires one backend's Chat: the close of a fresh session, the
// retirement, the browser, the lifecycle, the live turns and history.
type chatArea struct {
	lifetime context.Context
	launch   computerlaunch.Launch[*tasklaunch.Read, *shell.Config]
	scope    journal.Scope
	peer     wire.Context
	stores   *storageArea
	owned    *container
	// The runtime's own operations that Chat's owners call back.
	drain   func(context.Context) error
	freeze  func(context.Context) (repo.CleanRetirement, error)
	release func() error
	// The handoff owner and its binding, set by the handoff step.
	handoffs *handoffcap.Capability
	binding  handoff.Binding

	sessions    assembly.Once[*session.Service]
	retirements assembly.Once[*retirement.Service]
	exchanges   assembly.Lazy[*exchange.Client]
	physicals   assembly.Lazy[*browser.Client]
	ingresses   assembly.Lazy[*ChatIngress]
}

// session is the one close of this fresh session. Only a fresh session serves
// it, so another start never reaches its absent claim.
func (a *chatArea) session() *session.Service {
	return a.sessions.Get(func() *session.Service {
		return session.New(session.Deps{
			Gate:  new(sync.Mutex),
			Claim: a.owned.fresh,
			Drain: a.drain,
			// The mutation journal is read later in the start, before anything is served.
			Interrupted: func() bool { return a.owned.computer().historicalProcessUnknown },
		})
	})
}

// retirement is the one retirement of this backend generation. Composition
// retains the actual owner receipt; the Chat handoff capability owns publication,
// ACK, terminal and successor policy. No journal projection is promoted to a
// proof here. Completed Chat turns require exact durable results, explicit
// delivery ACK, and independently confirmed browser settlement.
func (a *chatArea) retirement() *retirement.Service {
	return a.retirements.Get(func() *retirement.Service {
		return retirement.New(retirement.Deps{
			Gate:    new(sync.Mutex),
			Owner:   a.handoffs,
			Binding: a.binding,
			Freeze:  a.freeze,
			Release: a.release,
		})
	})
}

// exchange is the host's half of the browser.
func (a *chatArea) exchange() (*exchange.Client, error) {
	return a.exchanges.Get(func() (*exchange.Client, error) { return BrowserExchange(a.lifetime, a.peer) })
}

// BrowserExchange is the exchange of one backend with the page that its desktop
// drives, in the bytes of the desktop's calls.
func BrowserExchange(lifetime context.Context, peer wire.Context) (*exchange.Client, error) {
	return exchange.New(lifetime, exchange.Config{
		ProfileID:         peer.ProfileId,
		BackendGeneration: peer.BackendGeneration,
		ValidID:           envelope.ValidID,
		NewID:             envelope.NewID,
	})
}

// physical is Chat's browser over that exchange.
func (a *chatArea) physical() (*browser.Client, error) {
	return a.physicals.Get(func() (*browser.Client, error) {
		live, err := a.exchange()
		if err != nil {
			return nil, err
		}
		return browser.New(a.lifetime, browser.Scope{
			ProfileID:         a.scope.ProfileID,
			BackendGeneration: a.scope.BackendGeneration,
		}, live, systemclock.System{})
	})
}

// openResults opens the durable result store beside the journal, in the store
// mode a fresh session selects.
func (a *chatArea) openResults(ctx context.Context) (*result.Repo, error) {
	chat := a.stores.chat
	return result.NewNative(ctx, a.lifetime, result.RootOf(chat), a.scope, result.TextLimits(), a.owned.fresh.StoreMode(a.launch.StoreMode))
}

// startLifecycle starts Chat's lifecycle capability, which opens the journal it
// was given.
func (a *chatArea) startLifecycle(ctx context.Context, physical *browser.Client) (*lifecycle.Capability, error) {
	return lifecycle.New(ctx, a.scope, lifecycle.Deps{
		Gate:             &sync.Mutex{},
		Journal:          a.owned.chat().records,
		Browser:          physical,
		Results:          a.owned.chat().results,
		ResultBytesLimit: lifecycle.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
}

// conversations are the live turns over the started lifecycle.
func (a *chatArea) conversations() (*ChatIngress, error) {
	return a.ingresses.Get(func() (*ChatIngress, error) {
		return NewChatIngress(a.owned.chat().lifecycle, a.peer, a.launch.OwnerID)
	})
}

// openHistory builds the reader authority that every historical Chat read and
// the retired archive share, the reader Chat selects for this start and the
// archive over the profile root.
func (a *chatArea) openHistory() error {
	owned, qualified, chat := a.owned, a.owned.profile, a.stores.chat
	return handoff.SelectHistory(handoff.HistorySelection{
		Retiring:  owned.chat().retirement != nil,
		Fresh:     owned.fresh != nil,
		StoreMode: handoff.StoreMode(a.launch.StoreMode),
		Authority: func() (err error) {
			owned.chat().historyAuthority, err = historycap.New(a.lifetime, capability.HistoryReadScope{
				ProfileID:         a.scope.ProfileID,
				BackendGeneration: a.scope.BackendGeneration,
				OwnerID:           a.launch.OwnerID,
			}, &sync.Mutex{}, func() error {
				_, _, err := qualified.Roots()
				return err
			})
			return err
		},
		Empty: func() (err error) {
			owned.chat().history, err = history.NewEmpty(history.Deps{
				Scope:     a.scope,
				Authority: owned.chat().historyAuthority,
			})
			return err
		},
		Recorded: func() (err error) {
			owned.chat().history, err = history.New(history.Deps{
				Origin:           owned.chat().historyOrigin,
				Authority:        owned.chat().historyAuthority,
				Results:          owned.chat().results,
				ResultBytesLimit: lifecycle.OutputBytesLimit,
			})
			return err
		},
		Archive: func() (err error) {
			owned.chat().retiredArchive, err = archive.New(a.scope, archive.Deps{
				Authority: owned.chat().historyAuthority,
				Store:     result.NewRetiredArchive(result.RetiredRootOf(a.launch.Profile, a.scope.ProfileID, chat.OwnerUID)),
			})
			return err
		},
	})
}

// Peer is the desktop context of these turns. Task's lifetime asks it.
func (c *ChatIngress) Peer() wire.Context { return c.peer }

// Owner is the identity every admitted conversation is bound to.
func (c *ChatIngress) Owner() string { return c.owner }

// NewChatIngress builds the published facade and the owner of the live turns over
// the same lifecycle, so that the handles of one belong to the other, and the
// service over that owner.
func NewChatIngress(chat *lifecycle.Capability, peer wire.Context, holder string) (*ChatIngress, error) {
	live, err := turncap.New(turncap.Deps{
		Conversations:     chat,
		ProfileID:         peer.ProfileId,
		BackendGeneration: peer.BackendGeneration,
		OwnerID:           holder,
		Resolver:          selection.New(),
		Owners:            approval.Owners{Gate: func() owner.Gate { return &sync.Mutex{} }},
		Consent:           consent.New(model.Client{}),
		Clock:             systemclock.System{},
		NewID:             envelope.NewID,
		Gate:              &sync.Mutex{},
		Pages:             &sync.Mutex{},
	})
	if err != nil {
		return nil, err
	}
	turns, err := turn.New(turn.Deps{Turns: live})
	if err != nil {
		return nil, err
	}
	facade := conversationapi.New(chat)
	return &ChatIngress{
		Turns:   conversationapi.NewTurns(live),
		peer:    peer,
		owner:   holder,
		Facade:  facade,
		Live:    live,
		Service: turns,
	}, nil
}

// IntentChat is one Chat facade as the read intents promote into it.
func IntentChat(facade *conversationapi.Server, retain intentpeer.Retain) *intentpeer.Client {
	return intentpeer.New(facade, retain, func() conversationapi.AccountGate { return &sync.Mutex{} })
}

// ShareChat installs the one Chat facade and turn registry the read intents
// promote into, before the first read admission: promotion and subsequent Follow
// must retain the original facade identity.
func ShareChat(chat *ChatIngress, held access.Root, intents *intent.Service) error {
	peer := chat.Peer()
	host := intent.ChatHost{
		ProfileID:         peer.ProfileId,
		BackendGeneration: peer.BackendGeneration,
		Owner:             chat.Owner(),
	}
	return intent.Share(intents, IntentChat(chat.Facade, intentpeer.Register(chat)), host, held.Identity())
}

// Contexts is what one launch keeps of the context of task conversations. It is
// the only one that opens the context store. A launch without a state directory
// has no store: nothing is recovered and nothing is concluded of the fence.
func Contexts(state func(func(string) error) error, fences func(directory string) (client.ContextFences, error)) (*continuity.Capability, error) {
	var recovery *continuity.Capability
	err := state(func(directory string) error {
		// The name the desktop app's store had: an old profile opens.
		store, err := sessionrepo.New(sessionrepo.Folder(directory), sessionrepo.Defaults())
		if err != nil {
			return err
		}
		root, err := fences(directory)
		if err != nil {
			return err
		}
		recovery = continuity.New(continuity.Deps{
			Store:   store,
			Tasks:   store,
			Traces:  store,
			Fences:  root,
			Clock:   clock.Client{},
			IDs:     sessionrepo.IDs{},
			Records: sessionrepo.NewRecovery(directory),
		})
		return nil
	})
	return recovery, err
}

// openJournal opens this start's journal the one way Chat selects for it.
func (a *storageArea) openJournal(ctx context.Context, chats *chatArea) error {
	return handoff.SelectJournal(a.owned.fresh != nil, a.launch.HostLifetimeID,
		func() (err error) {
			a.owned.chat().records, err = lifecyclerepo.New(ctx, lifecyclerepo.RootOf(a.chat), lifecyclerepo.Defaults())
			return err
		},
		func() error { return a.openHandoff(ctx, chats) })
}

// openHandoff opens this backend's handoff, wires its retirement, then opens
// the journal through the handoff owner's rule and keeps the history origin of
// a consumed predecessor. The repository is recorded from its construction, so
// a later failure still closes it.
func (a *storageArea) openHandoff(ctx context.Context, chats *chatArea) error {
	roots := handoffrepo.RootsOf(a.launch.Profile, a.chat)
	var err error
	a.owned.chat().handoffRepo, err = handoffrepo.New(ctx, roots)
	if err != nil {
		return err
	}
	holder, err := handoffcap.New(a.owned.chat().handoffRepo)
	if err != nil {
		return err
	}
	binding := handoff.Binding{
		ProfileID:         roots.ProfileID,
		BackendGeneration: a.generation,
		BuildID:           a.buildID,
		HostLifetimeID:    a.launch.HostLifetimeID,
		ChildLaunchID:     a.launch.ChildLaunchID,
		ParentRoot:        roots.Parent.Identity,
		ChatRoot:          roots.Chat.Identity,
	}
	chats.handoffs, chats.binding = holder, binding
	a.owned.chat().retirement = chats.retirement()
	opening := &lifecyclerepo.Opening{
		Root:   lifecyclerepo.RootOf(a.chat),
		Limits: lifecyclerepo.Defaults(),
	}
	opened, err := holder.Open(ctx, opening, envelope.NewID, handoff.Start{
		Mode:                       handoff.StoreMode(a.launch.StoreMode),
		Binding:                    binding,
		PreviousHostDrainConfirmed: a.launch.PreviousHostDrainConfirmed,
	})
	if err != nil {
		return err
	}
	a.owned.chat().historyOrigin, a.owned.chat().records = opened, opening.Journal
	return nil
}

// tabs is the one owner of the ChatGPT tabs of this run. It opens nothing
// until the host calls task.registry.open; a launch without a state directory
// gives it no repository, and that call is refused.
func tabs(state func(func(string) error) error, buildID string, contexts *continuity.Capability, computer *conversationpeer.Client) (*registry.Service, error) {
	parts := registry.Deps{
		Now:      systemclock.System{}.Now,
		NewID:    id.Random{}.New,
		Log:      log.Default(),
		Gate:     &sync.Mutex{},
		Contexts: contexts,
		Ready:    computer.Ready,
	}
	err := state(func(directory string) (err error) {
		parts.Repository, err = registryrepo.New(directory)
		if err != nil {
			return err
		}
		parts.Lease, err = lease.NewAdmission(directory, buildID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return registry.New(parts), nil
}
