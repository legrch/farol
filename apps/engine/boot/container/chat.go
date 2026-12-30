package container

import (
	"context"
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	chathistory "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/history"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	turnport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	chatarchive "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	chatsaved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	chatoperation "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chatread "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	chatsession "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	chattask "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	saved "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	contextct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	browser "github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	turnclock "github.com/legrch/farol/apps/engine/modules/chat/infra/clock"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/exchange"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/model"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/conversation"
	readintents "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/intent"
	savedrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/conversation"
	contextrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
	stagingrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/staging"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	conversationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
	intentct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	intentpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/intent"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
)

// chatArea wires one backend's Chat: the close of a fresh session, the
// retirement, the browser, the lifecycle, the live turns and history.
type chatArea struct {
	lifetime context.Context
	launch   launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]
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
			Interrupted: func() bool { return a.owned.historicalProcessUnknown }})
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
	return chatlifecycle.New(ctx, a.scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: a.owned.journal, Browser: physical, Results: a.owned.results, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
}

// conversations are the live turns over the started lifecycle.
func (a *chatArea) conversations() (*ChatIngress, error) {
	return a.ingresses.Get(func() (*ChatIngress, error) {
		return NewChatIngress(a.owned.chat, a.peer, a.launch.OwnerID)
	})
}

// openHistory builds the reader authority that every historical Chat read and
// the retired archive share, the reader Chat selects for this start and the
// archive over the profile root.
func (a *chatArea) openHistory() error {
	owned, qualified, chat := a.owned, a.owned.profile, a.stores.chat
	return chathandoff.ComposeHistory(chathandoff.HistorySelection{
		Retiring: owned.retirement != nil, Fresh: owned.fresh != nil, StoreMode: handoff.StoreMode(a.launch.StoreMode),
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

// readOnlyTask is the one owner of the read-only ChatGPT task: over the prepared
// task, Computer's read intents and the sender of the turns they become. A
// launch without a state directory has no prepared task, and so none.
func readOnlyTask(state func(func(string) error) error, prepared *chattask.Service, chat *ChatIngress, computer *ComputerIngress) (owned *chatread.Service, err error) {
	err = state(func(string) error {
		owned, err = chatread.New(chatread.Dependencies{
			Gate: gate.New(), Tasks: readTasks{prepared}, Models: selection.New(intent.SHA256{}), Sender: turnSender{chat.Sender},
			Intents: readintents.New(intentct.New(intentsvc.Previews{Service: computer.intents}), workspacerpc.ReadOver(computer.route.Selected), envelope.NewID),
			Clock:   systemclock.System{}, NewID: envelope.NewID,
		})
		return err
	})
	return owned, err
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
	err := host.Serves(peerOf(held), held.Identity().OwnerID)
	if err != nil {
		return err
	}
	return intentsvc.Share(intents, IntentChat(chat.Facade, func(id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) (string, conversation.Binding, error) {
		h, err := chat.Retain(id, binding, live, beforeSend)
		return h.ID, h.Binding, err
	}))
}

// Contexts is what one launch keeps of the context of task conversations. It is
// the only one that opens the context store. A launch without a state directory
// has no store: nothing is recovered and nothing is concluded of the fence.
func Contexts(state func(func(string) error) error, fences func(directory string) (turnport.ContextFences, error)) (*contextct.Contract, error) {
	var recovery *chatsession.Recovery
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
		fenced := chatsession.HoldFences(root)
		turns := chatsession.NewSummaryTurns(chatsession.SummaryDependencies{Traces: store, Fence: fenced})
		contexts, err := chatsession.NewContinuity(chatsession.ContinuityDependencies{
			Owner: chatsession.StoredOwner, Profile: chatsession.StoredProfile,
			Store: store, Tasks: store, Fences: fenced, Engine: turns,
			Clock: turnclock.System{}, IDs: contextrepo.IDs{}, Gate: gate.New(),
			Records: contextrepo.NewRecovery(directory)})
		if err != nil {
			return err
		}
		recovery = chatsession.NewRecovery(fenced, contexts)
		return nil
	})
	return contextct.New(recovery), err
}

// sealContexts is the close step of their recovery and removal: none begins
// after it, and no write follows it.
func sealContexts(tasks *registry.Service) desktoplifetime.Step {
	return func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := tasks.SealContexts(ctx, registry.SealContextsCommand{})
		return err
	}
}

// taskLedger is the shared journal as the prepared task records its operation.
type taskLedger struct{ ledger *chatoperation.Service }

func (l taskLedger) Prepare(ctx context.Context, id string) error {
	_, err := l.ledger.Prepare(ctx, chatoperation.PrepareCommand{ID: id, Kind: operation.Attachment})
	return err
}

func (l taskLedger) Intent(ctx context.Context, id string) (bool, error) {
	got, err := l.ledger.Intent(ctx, chatoperation.IntentCommand{ID: id})
	if err != nil {
		return false, err
	}
	return got.Granted, nil
}

func (l taskLedger) Discard(ctx context.Context, id string) error {
	_, err := l.ledger.Discard(ctx, chatoperation.DiscardCommand{ID: id})
	return err
}

func (l taskLedger) Retain(ctx context.Context, id string, result operation.Result) (operation.Record, error) {
	got, err := l.ledger.Retain(ctx, chatoperation.RetainCommand{ID: id, Result: result})
	if err != nil {
		return operation.Record{}, err
	}
	return got.Record, nil
}

// savedChatOwner is the one owner of the saved ChatGPT conversation, over the same
// state directory and beside the ledger. It reads nothing until the host asks; a
// launch without a state directory has none, and its calls are refused.
func (r *owners) savedChatOwner(state func(func(string) error) error) (owned *chatsaved.Service, err error) {
	err = state(func(directory string) error {
		records, err := savedrepo.New(directory)
		if err != nil {
			return err
		}
		owned, err = chatsaved.New(chatsaved.Dependencies{
			Gate: gate.New(), Records: records, Shared: sharedOperation{r.operations},
			Clock: turnclock.System{}, Log: log.Default(),
			// The read owner is wired below, before any command can run.
			Reserve: func() (bool, func(), error) {
				return chatread.Previews{Owner: r.reads}.Reserve()
			},
			Settings: conversationpeer.New(conversationct.New(settingssvc.Conversations{Settings: r.settings})),
		})
		return err
	})
	return owned, err
}

// taskSaved keeps the conversation that a finished task leaves.
type taskSaved struct{ saved *chatsaved.Service }

func (t taskSaved) Retain(ctx context.Context, id string, outcome saved.Outcome, page saved.Shown) (saved.Known, error) {
	got, err := t.saved.Retain(ctx, chatsaved.RetainCommand{OperationID: id, Outcome: outcome, Routed: page.Routed, Address: page.Address})
	if err != nil {
		return saved.Known{}, err
	}
	return got.Known, nil
}

// preparedTask is the one owner of the prepared ChatGPT task, with its private
// copies in the state directory. It touches nothing until the host asks; a
// launch without a state directory has none, and its calls are refused.
func preparedTask(state func(func(string) error) error, ledger *chatoperation.Service, saved *chatsaved.Service) (owned *chattask.Service, err error) {
	err = state(func(directory string) error {
		copies, err := stagingrepo.New(directory)
		if err != nil {
			return err
		}
		owned, err = chattask.New(chattask.Dependencies{Gate: gate.New(), Ledger: taskLedger{ledger}, Saved: taskSaved{saved}, Files: copies, Clock: turnclock.System{}, Log: log.Default()})
		return err
	})
	return owned, err
}
