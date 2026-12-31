package container

import (
	"context"
	"log"
	"path/filepath"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	handoffowner "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	chathistory "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/history"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	chatarchive "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/continuity"
	chatsaved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	historysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	chatoperation "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chatread "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	chatretirement "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	chatsession "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	chattask "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	browser "github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	turnclock "github.com/legrch/farol/apps/engine/modules/chat/infra/clock"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/exchange"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/lease"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/model"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	contextrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/intent"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
)

// chatOwners are the owners of Chat.
type chatOwners struct {
	browser          *exchange.Exchange
	conversations    *ChatIngress
	results          *result.Native
	journal          *chatrepo.Repository
	lifecycle        *chatlifecycle.Service
	handoffRepo      *handoffrepo.Repository
	historyOrigin    *handoffowner.Origin
	retirement       *chatretirement.Service
	session          *chatsession.Service
	historyAuthority *chathistory.Capability
	history          *historysvc.Service
	retiredArchive   *chatarchive.Service
	tabs             *registry.Service
	operations       *chatoperation.Service
	savedChat        *chatsaved.Service
	prepared         *chattask.Service
	reads            *chatread.Service
	contexts         *continuity.Service
}

// chat is Chat's owners.
func (r *container) chat() *chatOwners { return &r.chats }

// ChatIngress is one Chat owner's live turns as composition reaches them: the one
// service of them, the published turns over it and the one sender of them. Peer,
// Owner and Facade are what they were built with.
type ChatIngress struct {
	*conversation.Turns
	peer    wire.Context
	owner   string
	Facade  *conversation.Facade
	Service *turn.Service
	Sender  *dispatch.Service
}

func newChat(lifetime context.Context, r *container, stores *storageArea) *chatArea {
	return &chatArea{
		lifetime: lifetime, launch: stores.launch, peer: stores.peer(),
		scope:  journal.Scope{ProfileID: stores.launch.Profile.ProfileID, BackendGeneration: stores.generation},
		stores: stores, owned: stores.owned,
		drain: r.drainSession, freeze: r.freezeForRetirement, release: r.closeCodexRead,
	}
}

// chatArea wires one backend's Chat: the close of a fresh session, the
// retirement, the browser, the lifecycle, the live turns and history.
type chatArea struct {
	lifetime context.Context
	launch   launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]
	scope    journal.Scope
	peer     wire.Context
	stores   *storageArea
	owned    *container
	// The runtime's own operations that Chat's owners call back.
	drain   func(context.Context) error
	freeze  func(context.Context) (repo.CleanRetirement, error)
	release func() error
	// The handoff owner and its binding, set by the handoff step.
	handoffs *handoffowner.Capability
	binding  handoff.Binding

	sessions    assembly.Once[*chatsession.Service]
	retirements assembly.Once[*chatretirement.Service]
	exchanges   assembly.Lazy[*exchange.Exchange]
	physicals   assembly.Lazy[*browser.Adapter]
	ingresses   assembly.Lazy[*ChatIngress]
}

// session is the one close of this fresh session. Only a fresh session serves
// it, so another start never reaches its absent claim.
func (a *chatArea) session() *chatsession.Service {
	return a.sessions.Get(func() *chatsession.Service {
		return chatsession.New(chatsession.Dependencies{Gate: new(sync.Mutex), Claim: a.owned.fresh, Drain: a.drain,
			// The mutation journal is read later in the start, before anything is served.
			Interrupted: func() bool { return a.owned.computer().historicalProcessUnknown }})
	})
}

// drainSession is the retirement sequence for a fresh session, which publishes
// no receipt of its retirement.
func (r *container) drainSession(ctx context.Context) error {
	_, err := r.freezeForRetirement(ctx)
	return err
}

// retirement is the one retirement of this backend generation. Composition
// retains the actual owner receipt; the Chat handoff capability owns publication,
// ACK, terminal and successor policy. No journal projection is promoted to a
// proof here. Completed Chat turns require exact durable results, explicit
// delivery ACK, and independently confirmed browser settlement.
func (a *chatArea) retirement() *chatretirement.Service {
	return a.retirements.Get(func() *chatretirement.Service {
		return chatretirement.New(chatretirement.Dependencies{Gate: new(sync.Mutex), Owner: a.handoffs, Binding: a.binding, Freeze: a.freeze, Release: a.release})
	})
}

// exchange is the host's half of the browser.
func (a *chatArea) exchange() (*exchange.Exchange, error) {
	return a.exchanges.Get(func() (*exchange.Exchange, error) { return BrowserExchange(a.lifetime, a.peer) })
}

// BrowserExchange is the exchange of one backend with the page that its desktop
// drives, in the bytes of the desktop's calls.
func BrowserExchange(lifetime context.Context, peer wire.Context) (*exchange.Exchange, error) {
	return exchange.New(lifetime, exchange.Config{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration,
		ValidID: envelope.ValidID, NewID: envelope.NewID})
}

// physical is Chat's browser over that exchange.
func (a *chatArea) physical() (*browser.Adapter, error) {
	return a.physicals.Get(func() (*browser.Adapter, error) {
		exchange, err := a.exchange()
		if err != nil {
			return nil, err
		}
		return browser.New(a.lifetime, browser.Scope{ProfileID: a.scope.ProfileID, BackendGeneration: a.scope.BackendGeneration}, exchange, systemclock.System{})
	})
}

// openResults opens the durable result store beside the journal, in the store
// mode a fresh session selects.
func (a *chatArea) openResults(ctx context.Context) (*result.Native, error) {
	chat := a.stores.chat
	return result.NewNative(ctx, a.lifetime, result.Root{Path: chat.Path, ProfileID: chat.ProfileID, Identity: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}}, a.scope, result.TextLimits(), a.owned.fresh.StoreMode(a.launch.StoreMode))
}

// startLifecycle starts Chat's lifecycle service, which opens the journal it
// was given.
func (a *chatArea) startLifecycle(ctx context.Context, physical *browser.Adapter) (*chatlifecycle.Service, error) {
	return chatlifecycle.New(ctx, a.scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: a.owned.chat().journal, Browser: physical, Results: a.owned.chat().results, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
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
		Retiring: owned.chat().retirement != nil, Fresh: owned.fresh != nil, StoreMode: handoff.StoreMode(a.launch.StoreMode),
		Authority: func() (err error) {
			owned.chat().historyAuthority, err = chathistory.New(a.lifetime, capability.HistoryReadScope{ProfileID: a.scope.ProfileID, BackendGeneration: a.scope.BackendGeneration, OwnerID: a.launch.OwnerID}, gate.New(), func() error {
				_, _, err := qualified.Roots()
				return err
			})
			return err
		},
		Empty: func() (err error) {
			owned.chat().history, err = historysvc.NewEmpty(historysvc.Dependencies{Scope: a.scope, Authority: owned.chat().historyAuthority})
			return err
		},
		Recorded: func() (err error) {
			owned.chat().history, err = historysvc.New(historysvc.Dependencies{Origin: owned.chat().historyOrigin, Authority: owned.chat().historyAuthority, Results: owned.chat().results, ResultBytesLimit: chatlifecycle.OutputBytesLimit})
			return err
		},
		Archive: func() (err error) {
			owned.chat().retiredArchive, err = chatarchive.New(a.scope, chatarchive.Dependencies{Authority: owned.chat().historyAuthority, Store: result.NewRetiredArchive(result.Root{Path: a.launch.Profile.Root, ProfileID: a.scope.ProfileID, Identity: journal.Root{Device: a.launch.Profile.Device, Inode: a.launch.Profile.Inode, OwnerUID: chat.OwnerUID}})})
			return err
		},
	})
}

// Peer is the desktop context of these turns. Task's lifetime asks it.
func (c *ChatIngress) Peer() wire.Context { return c.peer }

// Owner is the identity every admitted conversation is bound to.
func (c *ChatIngress) Owner() string { return c.owner }

// NewChatIngress builds the published facade and the service of the live turns over
// the same owner, so that the handles of one belong to the other.
func NewChatIngress(chat *chatlifecycle.Service, peer wire.Context, owner string) (*ChatIngress, error) {
	turns, err := turn.New(turn.Dependencies{
		Conversations: chatlifecycle.NewConversations(chat),
		ProfileID:     peer.ProfileId, BackendGeneration: peer.BackendGeneration, OwnerID: owner,
		Resolver: selection.New(intent.SHA256{}),
		Owners:   approval.Owners{Gate: func() domainowner.Gate { return gate.New() }},
		Consent:  consent.New(model.Browser{}),
		Clock:    systemclock.System{}, NewID: envelope.NewID, Gate: gate.New(),
	})
	if err != nil {
		return nil, err
	}
	sender, err := dispatch.New(dispatch.Dependencies{Gate: gate.New(), Turns: turn.Dispatched{Turns: turns}, Clock: systemclock.System{}})
	if err != nil {
		return nil, err
	}
	facade := conversation.New(chatlifecycle.For(chat))
	return &ChatIngress{Turns: conversation.NewTurns(facade, turn.Registry{Turns: turns}), peer: peer, owner: owner, Facade: facade, Service: turns, Sender: sender}, nil
}

// IntentChat is one Chat facade as the read intents promote into it.
func IntentChat(facade *conversation.Facade, retain intentpeer.Retain) *intentpeer.Chat {
	return intentpeer.New(facade, retain, func() conversation.AccountGate { return gate.New() })
}

// ShareChat installs the one Chat facade and turn registry the read intents
// promote into, before the first read admission: promotion and subsequent Follow
// must retain the original facade identity.
func ShareChat(chat *ChatIngress, held rootinfra.Root, intents *intentsvc.Service) error {
	if err := connectorrpc.Owned(chat != nil, intents != nil); err != nil {
		return err
	}
	host := connectorrpc.ChatHost{Facade: chat.Facade != nil, Peer: chat.Peer(), Owner: chat.Owner()}
	err := host.Serves(held.Peer(), held.Identity().OwnerID)
	if err != nil {
		return err
	}
	return intentsvc.Share(intents, IntentChat(chat.Facade, intentpeer.Register(chat)))
}

// Contexts is what one launch keeps of the context of task conversations. It is
// the only one that opens the context store. A launch without a state directory
// has no store: nothing is recovered and nothing is concluded of the fence.
func Contexts(state func(func(string) error) error, fences func(directory string) (turnport.ContextFences, error)) (*continuity.Service, error) {
	var recovery *continuity.Service
	err := state(func(directory string) error {
		// The name the desktop app's store had: an old profile opens.
		store, err := contextrepo.New(filepath.Join(directory, "context-continuity"), contextrepo.Defaults())
		if err != nil {
			return err
		}
		root, err := fences(directory)
		if err != nil {
			return err
		}
		fenced := continuity.HoldFences(root)
		turns := continuity.NewSummaryTurns(continuity.SummaryDependencies{Traces: store, Fence: fenced})
		contexts, err := continuity.NewContinuity(continuity.ContinuityDependencies{
			Owner: continuity.StoredOwner, Profile: continuity.StoredProfile,
			Store: store, Tasks: store, Fences: fenced, Engine: turns,
			Clock: turnclock.System{}, IDs: contextrepo.IDs{}, Gate: gate.New(),
			Records: contextrepo.NewRecovery(directory)})
		if err != nil {
			return err
		}
		recovery = continuity.New(fenced, contexts)
		return nil
	})
	return recovery, err
}

func (a *storageArea) journalRoot() chatrepo.Root {
	return chatrepo.Root{Path: a.chat.Path, ProfileID: a.chat.ProfileID, Device: a.chat.Device, Inode: a.chat.Inode, OwnerUID: a.chat.OwnerUID}
}

func (a *storageArea) journalLimits() chatrepo.Limits {
	return chatrepo.Limits{Bytes: 1048576, Records: 4096}
}

// openJournal opens this start's journal the one way Chat selects for it.
func (a *storageArea) openJournal(ctx context.Context, chats *chatArea) error {
	return handoff.SelectJournal(a.owned.fresh != nil, a.launch.HostLifetimeID,
		func() (err error) {
			a.owned.chat().journal, err = chatrepo.New(ctx, a.journalRoot(), a.journalLimits())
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
	owner, err := handoffowner.New(a.owned.chat().handoffRepo)
	if err != nil {
		return err
	}
	binding := handoff.Binding{ProfileID: roots.ProfileID, BackendGeneration: a.generation, BuildID: a.buildID, HostLifetimeID: a.launch.HostLifetimeID, ChildLaunchID: a.launch.ChildLaunchID, ParentRoot: roots.Parent.Identity, ChatRoot: roots.Chat.Identity}
	chats.handoffs, chats.binding = owner, binding
	a.owned.chat().retirement = chats.retirement()
	journal := &chatrepo.Opening{Root: a.journalRoot(), Limits: a.journalLimits()}
	opened, err := owner.Open(ctx, journal, envelope.NewID, handoff.Start{Mode: handoff.StoreMode(a.launch.StoreMode), Binding: binding, PreviousHostDrainConfirmed: a.launch.PreviousHostDrainConfirmed})
	if err != nil {
		return err
	}
	a.owned.chat().historyOrigin, a.owned.chat().journal = opened, journal.Journal
	return nil
}

// tabs is the one owner of the ChatGPT tabs of this run. It opens nothing
// until the host calls task.registry.open; a launch without a state directory
// gives it no repository, and that call is refused.
func tabs(state func(func(string) error) error, buildID string, contexts *continuity.Service) (*registry.Service, error) {
	parts := registry.Dependencies{Now: systemclock.System{}.Now, NewID: id.Random{}.New, Log: log.Default(), Gate: &sync.Mutex{}, Contexts: continuity.Registry{Service: contexts}}
	err := state(func(directory string) (err error) {
		parts.Repository, err = registryrepo.New(filepath.Join(directory, "live-tasks"))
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
