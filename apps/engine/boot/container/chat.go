package container

import (
	"context"
	"log"
	"sync"

	continuitycap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/continuity"
	handoffcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/handoff"
	historycap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/history"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	conversationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	historysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	operationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	retirementsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	tasksvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	browserclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	clockclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/clock"
	exchangeclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/exchange"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/conversation"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	sessionrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
	computerlaunchcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	tasklaunchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
)

// chatOwners are the owners of Chat.
type chatOwners struct {
	browser          *exchangeclient.Client
	conversations    *ChatIngress
	results          *resultrepo.Repo
	records          *lifecyclerepo.Repo
	lifecycle        *lifecyclecap.Capability
	handoffRepo      *handoffrepo.Repo
	historyOrigin    *handoffcap.Origin
	retirement       *retirementsvc.Service
	session          *sessionsvc.Service
	historyAuthority *historycap.Capability
	history          *historysvc.Service
	retiredArchive   *archivesvc.Service
	tabs             *registrysvc.Service
	operations       *operationsvc.Service
	savedChat        *conversationsvc.Service
	prepared         *tasksvc.Service
	reads            *readsvc.Service
	contexts         *continuitycap.Capability
}

// chat is Chat's owners.
func (r *container) chat() *chatOwners {
	return &r.chats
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
	launch   computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config]
	scope    journal.Scope
	peer     wire.Context
	stores   *storageArea
	owned    *container
	// The runtime's own operations that Chat's owners call back.
	drain   func(context.Context) error
	freeze  func(context.Context) (repoport.CleanRetirement, error)
	release func() error
	// The handoff owner and its binding, set by the handoff step.
	handoffs *handoffcap.Capability
	binding  handoff.Binding

	sessions    assembly.Once[*sessionsvc.Service]
	retirements assembly.Once[*retirementsvc.Service]
	exchanges   assembly.Lazy[*exchangeclient.Client]
	physicals   assembly.Lazy[*browserclient.Client]
	ingresses   assembly.Lazy[*ChatIngress]
}

// session is the one close of this fresh session. Only a fresh session serves
// it, so another start never reaches its absent claim.
func (a *chatArea) session() *sessionsvc.Service {
	return a.sessions.Get(func() *sessionsvc.Service {
		return sessionsvc.New(sessionsvc.Deps{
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
func (a *chatArea) retirement() *retirementsvc.Service {
	return a.retirements.Get(func() *retirementsvc.Service {
		return retirementsvc.New(retirementsvc.Deps{
			Gate:    new(sync.Mutex),
			Owner:   a.handoffs,
			Binding: a.binding,
			Freeze:  a.freeze,
			Release: a.release,
		})
	})
}

// exchange is the host's half of the browser.
func (a *chatArea) exchange() (*exchangeclient.Client, error) {
	return a.exchanges.Get(func() (*exchangeclient.Client, error) { return BrowserExchange(a.lifetime, a.peer) })
}

// BrowserExchange is the exchange of one backend with the page that its desktop
// drives, in the bytes of the desktop's calls.
func BrowserExchange(lifetime context.Context, peer wire.Context) (*exchangeclient.Client, error) {
	return exchangeclient.New(lifetime, exchangeclient.Config{
		ProfileID:         peer.ProfileId,
		BackendGeneration: peer.BackendGeneration,
		ValidID:           envelope.ValidID,
		NewID:             envelope.NewID,
	})
}

// physical is Chat's browser over that exchange.
func (a *chatArea) physical() (*browserclient.Client, error) {
	return a.physicals.Get(func() (*browserclient.Client, error) {
		live, err := a.exchange()
		if err != nil {
			return nil, err
		}
		return browserclient.New(a.lifetime, browserclient.Scope{
			ProfileID:         a.scope.ProfileID,
			BackendGeneration: a.scope.BackendGeneration,
		}, live, systemclock.System{})
	})
}

// openResults opens the durable result store beside the journal, in the store
// mode a fresh session selects.
func (a *chatArea) openResults(ctx context.Context) (*resultrepo.Repo, error) {
	chat := a.stores.chat
	return resultrepo.NewNative(ctx, a.lifetime, resultrepo.RootOf(chat), a.scope, resultrepo.TextLimits(), a.owned.fresh.StoreMode(a.launch.StoreMode))
}

// startLifecycle starts Chat's lifecycle capability, which opens the journal it
// was given.
func (a *chatArea) startLifecycle(ctx context.Context, physical *browserclient.Client) (*lifecyclecap.Capability, error) {
	return lifecyclecap.New(ctx, a.scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          a.owned.chat().records,
		Browser:          physical,
		Results:          a.owned.chat().results,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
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
			owned.chat().historyAuthority, err = historycap.New(a.lifetime, capabilityport.HistoryReadScope{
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
			owned.chat().history, err = historysvc.NewEmpty(historysvc.Deps{
				Scope:     a.scope,
				Authority: owned.chat().historyAuthority,
			})
			return err
		},
		Recorded: func() (err error) {
			owned.chat().history, err = historysvc.New(historysvc.Deps{
				Origin:           owned.chat().historyOrigin,
				Authority:        owned.chat().historyAuthority,
				Results:          owned.chat().results,
				ResultBytesLimit: lifecyclecap.OutputBytesLimit,
			})
			return err
		},
		Archive: func() (err error) {
			owned.chat().retiredArchive, err = archivesvc.New(a.scope, archivesvc.Deps{
				Authority: owned.chat().historyAuthority,
				Store:     resultrepo.NewRetiredArchive(resultrepo.RetiredRootOf(a.launch.Profile, a.scope.ProfileID, chat.OwnerUID)),
			})
			return err
		},
	})
}

// Contexts is what one launch keeps of the context of task conversations. It is
// the only one that opens the context store. A launch without a state directory
// has no store: nothing is recovered and nothing is concluded of the fence.
func Contexts(state func(func(string) error) error, fences func(directory string) (clientport.ContextFences, error)) (*continuitycap.Capability, error) {
	var recovery *continuitycap.Capability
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
		recovery = continuitycap.New(continuitycap.Deps{
			Store:   store,
			Tasks:   store,
			Traces:  store,
			Fences:  root,
			Clock:   clockclient.Client{},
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
	opened, err := holder.Open(ctx, handoffcap.OpenParams{
		Opening:    opening,
		NewAttempt: envelope.NewID,
		Start: handoff.Start{
			Mode:                       handoff.StoreMode(a.launch.StoreMode),
			Binding:                    binding,
			PreviousHostDrainConfirmed: a.launch.PreviousHostDrainConfirmed,
		},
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
func tabs(state func(func(string) error) error, buildID string, contexts *continuitycap.Capability, computer *conversationpeer.Client) (*registrysvc.Service, error) {
	parts := registrysvc.Deps{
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
		parts.Lease, err = leaseclient.NewAdmission(directory, buildID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return registrysvc.New(parts), nil
}
