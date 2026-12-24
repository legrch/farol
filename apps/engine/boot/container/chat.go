package container

import (
	"context"
	"errors"
	"log"
	"maps"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	chatarchive "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chathistory "github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	chatread "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	chatroute "github.com/legrch/farol/apps/engine/modules/chat/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/selection"
	chatsession "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/start"
	chattask "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	browserdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/browser"
	contextdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/continuity"
	dispatchdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/dispatch"
	readdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/read"
	retirementdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/retirement"
	routedesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/route"
	sessiondesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/session"
	taskdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/task"
	turndesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	browser "github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	turnclock "github.com/legrch/farol/apps/engine/modules/chat/infra/clock"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	turnid "github.com/legrch/farol/apps/engine/modules/chat/infra/id"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/model"
	readintents "github.com/legrch/farol/apps/engine/modules/chat/infra/peer/intent"
	turntasks "github.com/legrch/farol/apps/engine/modules/chat/infra/peer/task"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/admission"
	contextrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/command/launch"
	intentct "github.com/legrch/farol/apps/engine/modules/computer/contracts/intent"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	relaydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/relay"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peer/intent"
	relaypeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peer/relay"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	turncontract "github.com/legrch/farol/apps/engine/modules/task/contracts/turn"
	"github.com/legrch/farol/apps/engine/modules/task/desktop/delegation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
)

// chatArea wires one backend's Chat: the close of a fresh session, the
// retirement, the browser, the lifecycle, the conversation ingress and history.
type chatArea struct {
	lifetime context.Context
	launch   launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]
	scope    journal.Scope
	peer     wire.Context
	stores   *storageArea
	owned    *owners
	// The runtime's own operations that Chat's owners call back.
	drain   func(context.Context) error
	freeze  func(context.Context) (repo.CleanRetirement, error)
	release func() error
	// The handoff owner and its binding, set by the handoff step.
	handoffs *chathandoff.Service
	binding  handoff.Binding

	sessions    assembly.Once[*chatsession.Service]
	retirements assembly.Once[*chathandoff.Retirement]
	exchanges   assembly.Lazy[*browserdesktop.Exchange]
	physicals   assembly.Lazy[*browser.Adapter]
	ingresses   assembly.Lazy[*ChatIngress]
}

// session is the one close of this fresh session. Only a fresh session serves
// it, so another start never reaches its absent claim.
func (a *chatArea) session() *chatsession.Service {
	return a.sessions.Get(func() *chatsession.Service {
		return chatsession.New(chatsession.Dependencies{Gate: new(sync.Mutex), Claim: a.owned.fresh, Drain: a.drain})
	})
}

// drainSession is the retirement sequence for a fresh session, which publishes
// no receipt of its retirement.
func (r *nativeRuntime) drainSession(ctx context.Context) error {
	_, err := r.freezeForRetirement(ctx)
	return err
}

// retirement is the one retirement of this backend generation. Composition
// retains the actual owner receipt; the Chat handoff service owns publication,
// ACK, terminal and successor policy. No journal projection is promoted to a
// proof here. Completed Chat turns require exact durable results, explicit
// delivery ACK, and independently confirmed browser settlement.
func (a *chatArea) retirement() *chathandoff.Retirement {
	return a.retirements.Get(func() *chathandoff.Retirement {
		return chathandoff.NewRetirement(chathandoff.RetirementDependencies{Gate: new(sync.Mutex), Owner: a.handoffs, Binding: a.binding, Freeze: a.freeze, Release: a.release})
	})
}

func (r *nativeRuntime) retirementMethods() map[string]envelope.Method {
	return retirementdesktop.Methods(r.retirement)
}

func (r *nativeRuntime) freshSessionMethods() map[string]envelope.Method {
	return sessiondesktop.Methods(r.session, r.historicalProcessUnknown)
}

// exchange is the host's half of the browser.
func (a *chatArea) exchange() (*browserdesktop.Exchange, error) {
	return a.exchanges.Get(func() (*browserdesktop.Exchange, error) { return browserdesktop.New(a.lifetime, a.peer) })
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
	return chatlifecycle.New(ctx, a.scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: a.owned.journal, Browser: physical, Results: a.owned.results, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
}

// conversations is the desktop surface over the started lifecycle.
func (a *chatArea) conversations() (*ChatIngress, error) {
	return a.ingresses.Get(func() (*ChatIngress, error) {
		return NewChatIngress(conversation.New(a.owned.chat), a.peer, a.launch.OwnerID)
	})
}

// openHistory builds the reader authority that every historical Chat read and
// the retired archive share, the reader Chat selects for this start and the
// archive over the profile root.
func (a *chatArea) openHistory() error {
	owned, qualified, chat := a.owned, a.owned.profile, a.stores.chat
	return chathandoff.ComposeHistory(chathandoff.HistorySelection{
		Retiring: owned.retirement != nil, Fresh: owned.fresh != nil, StoreMode: repo.StoreMode(a.launch.StoreMode),
		Authority: func() (err error) {
			owned.historyAuthority, err = chathistory.New(a.lifetime, capability.HistoryReadScope{ProfileID: a.scope.ProfileID, BackendGeneration: a.scope.BackendGeneration, OwnerID: a.launch.OwnerID}, gate.New(), func() error {
				_, _, err := qualified.Roots()
				return err
			})
			return err
		},
		Empty: func() (err error) {
			owned.history, err = chathandoff.NewEmptyHistoryReader(a.scope, owned.historyAuthority)
			return err
		},
		Recorded: func() (err error) {
			owned.history, err = chathandoff.NewHistoryReader(owned.historyOrigin, chathandoff.HistoryDependencies{Authority: owned.historyAuthority, Results: owned.results, ResultBytesLimit: chatlifecycle.OutputBytesLimit})
			return err
		},
		Archive: func() (err error) {
			owned.retiredArchive, err = chatarchive.New(a.scope, chatarchive.Dependencies{Authority: owned.historyAuthority, Store: result.NewRetiredArchive(result.Root{Path: a.launch.Profile.Root, ProfileID: a.scope.ProfileID, Identity: journal.Root{Device: a.launch.Profile.Device, Inode: a.launch.Profile.Inode, OwnerUID: chat.OwnerUID}})})
			return err
		},
	})
}

// ChatIngress is the desktop surface of one Chat owner: the conversation
// adapter, which owns the handle registry, and the one sender of its turns.
type ChatIngress struct {
	*turndesktop.Ingress
	sender *dispatch.Service
}

// Methods is the conversations' whole method set.
func (s *ChatIngress) Methods() map[string]envelope.Method {
	methods := s.Ingress.Methods()
	maps.Copy(methods, dispatchdesktop.Methods(s.sender))
	return methods
}

func NewChatIngress(facade *conversation.Facade, peer wire.Context, owner string) (*ChatIngress, error) {
	consents := consent.New(model.Browser{})
	starts := start.New(start.Dependencies{
		Resolver: selection.Resolver{Digests: intent.SHA256{}},
		Owners:   approval.Owners{Gate: func() domainowner.Gate { return gate.New() }},
		Consent:  consents,
		NewID:    envelope.NewID,
	})
	conversations, err := turndesktop.New(turndesktop.Config{Facade: facade, Peer: peer, Owner: owner, Starts: starts, Consent: consents, Clock: systemclock.System{}})
	if err != nil {
		return nil, err
	}
	sender, err := dispatch.New(dispatch.Dependencies{Gate: gate.New(), Turns: conversations, Clock: systemclock.System{}})
	if err != nil {
		return nil, err
	}
	return &ChatIngress{Ingress: conversations, sender: sender}, nil
}

// readOnlyTask is the one owner of the read-only ChatGPT task: over the prepared
// task, Computer's read intents and the sender of the turns they become. A
// launch without a state directory has no prepared task, and so none.
func readOnlyTask(state func(func(string) error) error, prepared *chattask.Service, chat *ChatIngress, computer *ComputerIngress) (owned *chatread.Service, err error) {
	err = state(func(string) error {
		owned, err = chatread.New(chatread.Dependencies{
			Gate: gate.New(), Tasks: readTasks{prepared}, Models: selection.Resolver{Digests: intent.SHA256{}}, Sender: turnSender{chat.sender},
			Intents: readintents.New(intentct.New(computer.intents), computer.route.Read, envelope.NewID),
			Clock:   systemclock.System{}, NewID: envelope.NewID,
		})
		return err
	})
	return owned, err
}

func readOnlyMethods(owner *chatread.Service) func() map[string]envelope.Method {
	return func() map[string]envelope.Method {
		return readdesktop.Methods(owner, readdesktop.Mapping{Facts: taskdesktop.Facts, Models: turndesktop.ModelPolicy, Capture: turndesktop.WireCapture})
	}
}

// IntentChat is one Chat facade as the read intents promote into it.
func IntentChat(facade *conversation.Facade, retain intentpeer.Retain) *intentpeer.Chat {
	return intentpeer.New(facade, retain, func() conversation.AccountGate { return gate.New() })
}

// NewChatComputerIngress serves the one existing Chat/Computer join to the Chat
// host. The join owns neither an executor nor a queue.
func NewChatComputerIngress(chat *ChatIngress, computer *ComputerIngress) (*relaydesktop.Adapter, error) {
	if err := connectordesktop.Owned(computer != nil); err != nil {
		return nil, err
	}
	return ChatComputer(chat, computer.held, computer.root, computer.intents, computercapability.RelayMutations{})
}

// ChatComputer builds the relay over the Chat turn registry and serves it to the
// Chat host. It installs the one Chat facade and turn registry the read intents
// promote into before the first read admission: promotion and subsequent Follow
// must retain the original facade identity.
func ChatComputer(chat *ChatIngress, held accessrepo.Root, root *publication.Service, intents *intentsvc.Service, mutations computercapability.RelayMutations) (*relaydesktop.Adapter, error) {
	if err := connectordesktop.Owned(chat != nil, root != nil); err != nil {
		return nil, err
	}
	host := relaydesktop.Host{Facade: chat.Facade() != nil, Peer: chat.Peer(), Owner: chat.Owner()}
	err := host.Serves(peerOf(held), held.Identity().OwnerID)
	if err != nil {
		return nil, err
	}
	_, err = intents.Share(context.Background(), intentsvc.ShareCommand{Chat: IntentChat(chat.Facade(), func(id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) (string, conversation.Binding) {
		h := chat.Retain(id, binding, live, beforeSend)
		return h.ID, h.Binding
	})})
	if err != nil {
		return nil, err
	}
	turns := relaypeer.New(func(id string) (conversation.Binding, *conversation.Handle, error) {
		h, err := chat.Get(id)
		return h.Binding, h.Conversation, err
	}, workspacect.StoreUnavailable)
	owner, err := ComputerRelay(held, root, turns, mutations)
	if err != nil {
		return nil, err
	}
	return relaydesktop.New(owner, chat.Peer()), nil
}

// Turns is the Route B turn service of one launch over the live tasks it writes
// to, as the desktop app reaches it. A launch without a state directory has no
// records and no service, and every chat.route call is then refused as
// unavailable.
func Turns(state func(func(string) error) error, tasks *registry.Service, clock turnport.Clock) (*routedesktop.Turns, error) {
	queue := routedesktop.NewQueue()
	// wire: the task calls, which the close waits for also past their bound.
	calls := turntasks.New(turncontract.New(tasks), queue.Changed)
	var turns *chatroute.Service
	err := state(func(directory string) error {
		// The name the desktop app's provider has: either reads the other's records.
		records, err := admission.New(filepath.Join(directory, "provider-turns"), clock)
		if err != nil {
			return err
		}
		turns, err = chatroute.New(chatroute.Dependencies{Gate: gate.New(), Records: records, Tasks: calls,
			Page: queue, Host: queue, Clock: clock, Entropy: turnid.Random{}, Log: log.Default()})
		return err
	})
	if err != nil {
		return nil, err
	}
	return routedesktop.New(turns, queue, calls), nil
}

// Contexts is the owner of the context of task conversations of one launch, as
// the desktop app reaches it. It is the only one that opens the context store.
// A launch without a state directory has no store, and every chat.session call
// is then refused as unavailable.
func Contexts(state func(func(string) error) error, fences func(directory string) (turnport.ContextFences, error)) (*contextdesktop.Adapter, error) {
	var build contextdesktop.Build
	err := state(func(directory string) error {
		// The name the desktop app's store had: an old profile opens.
		store, err := contextrepo.New(filepath.Join(directory, "context-continuity"), contextrepo.Defaults())
		if err != nil {
			return err
		}
		fenced, err := fences(directory)
		if err != nil {
			return err
		}
		build = func(owner, profile string, ports contextdesktop.Ports) (contextdesktop.Contexts, error) {
			turns := chatsession.NewSummaryTurns(chatsession.SummaryDependencies{
				Traces: store, Checkpoints: store, Pages: ports.Pages, Fence: fenced, Gate: gate.New()})
			return chatsession.NewContinuity(chatsession.ContinuityDependencies{Owner: owner, Profile: profile,
				Store: store, Tasks: store, Fences: fenced, Engine: turns, Codec: ports.Codec,
				Clock: turnclock.System{}, IDs: contextrepo.IDs{}, Gate: gate.New(), Persisted: ports.Persisted,
				Records: contextrepo.NewRecovery(directory)})
		}
		return nil
	})
	return contextdesktop.New(build), err
}

// sealContexts is the close step of that owner: no wait on the desktop is left
// and no write of the store follows.
func sealContexts(contexts *contextdesktop.Adapter) desktoplifetime.Step {
	return func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return contexts.Seal(ctx)
	}
}

// sealWriters ends what still writes turn records, tasks and contexts.
func sealWriters(ctx context.Context, turns *routedesktop.Turns, contexts *contextdesktop.Adapter) error {
	return errors.Join(turns.Seal(ctx), contexts.Seal(ctx))
}

// liveTurns is the live tasks of a run, the Route B turns over them and the
// context owner beside them. The tasks are answered also when the rest cannot be
// built, for the close.
func liveTurns(tasks *taskArea, state func(func(string) error) error, buildID string, fences func(string) (turnport.ContextFences, error)) (*registry.Service, *routedesktop.Turns, *contextdesktop.Adapter, error) {
	live, err := tasks.liveTasks(state, buildID)
	if err != nil {
		return nil, nil, nil, err
	}
	turns, err := Turns(state, live, turnclock.System{})
	if err != nil {
		return live, turns, nil, err
	}
	contexts, err := Contexts(state, fences)
	return live, turns, contexts, err
}

// CloseTasks closes the turns and then gives up the live tasks, in that order: a
// turn still in flight writes its end first. Neither can hang the close.
func CloseTasks(turns *routedesktop.Turns, tasks *registry.Service) desktoplifetime.Step {
	return turns.Closing(desktoplifetime.Owned(tasks, func(s *registry.Service) error {
		_, err := s.Close(context.Background(), registry.CloseCommand{})
		return err
	}))
}
