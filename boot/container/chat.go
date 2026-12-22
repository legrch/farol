package container

import (
	"context"
	"maps"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/app/services/approval"
	chatarchive "github.com/legrch/farol/modules/chat/app/services/archive"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chathistory "github.com/legrch/farol/modules/chat/app/services/history"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/modules/chat/app/services/selection"
	chatsession "github.com/legrch/farol/modules/chat/app/services/session"
	"github.com/legrch/farol/modules/chat/app/services/start"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	browserdesktop "github.com/legrch/farol/modules/chat/desktop/browser"
	retirementdesktop "github.com/legrch/farol/modules/chat/desktop/retirement"
	sessiondesktop "github.com/legrch/farol/modules/chat/desktop/session"
	turndesktop "github.com/legrch/farol/modules/chat/desktop/turn"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/modules/chat/domain/owner"
	browser "github.com/legrch/farol/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/modules/chat/infra/codec"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	"github.com/legrch/farol/modules/chat/infra/model"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/modules/chat/infra/result"
	"github.com/legrch/farol/modules/chat/infra/sse"
	computercapability "github.com/legrch/farol/modules/computer/app/ports/capability"
	computerpeer "github.com/legrch/farol/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	launchcommand "github.com/legrch/farol/modules/computer/command/launch"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	relaydesktop "github.com/legrch/farol/modules/computer/desktop/relay"
	intentpeer "github.com/legrch/farol/modules/computer/infra/peer/intent"
	relaypeer "github.com/legrch/farol/modules/computer/infra/peer/relay"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
)

// composeSession builds the one close of this fresh session. Only a fresh
// session serves it, so another start never reaches its absent claim.
func (r *NativeRuntime) composeSession() {
	r.session = chatsession.New(chatsession.Dependencies{Gate: new(sync.Mutex), Claim: r.fresh, Drain: r.drainSession})
}

// drainSession is the retirement sequence for a fresh session, which publishes
// no receipt of its retirement.
func (r *NativeRuntime) drainSession(ctx context.Context) error {
	_, err := r.freezeForRetirement(ctx)
	return err
}

// composeRetirement builds the one retirement of this backend generation.
// Composition retains the actual owner receipt; the Chat handoff service owns
// publication, ACK, terminal and successor policy. No journal projection is
// promoted to a proof here. Completed Chat turns require exact durable results,
// explicit delivery ACK, and independently confirmed browser settlement.
func (r *NativeRuntime) composeRetirement(owner *chathandoff.Service, binding handoff.Binding) {
	r.retirement = chathandoff.NewRetirement(chathandoff.RetirementDependencies{Gate: new(sync.Mutex), Owner: owner, Binding: binding, Freeze: r.freezeForRetirement, Release: r.closeCodexRead})
}

func (r *NativeRuntime) retirementMethods() map[string]desktop.Method {
	return retirementdesktop.Methods(r.retirement)
}

func (r *NativeRuntime) freshSessionMethods() map[string]desktop.Method {
	return sessiondesktop.Methods(r.session, r.historicalProcessUnknown)
}

// composeJournal opens this start's journal the one way Chat selects for it.
func (r *NativeRuntime) composeJournal(ctx context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], generation string, chat profile.Root) error {
	root := chatrepo.Root{Path: chat.Path, ProfileID: chat.ProfileID, Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	limits := chatrepo.Limits{Bytes: 1048576, Records: 4096}
	return chathandoff.OpenJournal(ctx, chathandoff.JournalCommand{Fresh: r.fresh != nil, HostLifetimeID: launch.HostLifetimeID,
		Strict: func(ctx context.Context) (err error) {
			r.journal, err = chatrepo.New(ctx, root, limits)
			return err
		},
		Handoff: func(ctx context.Context) error { return r.composeHandoff(ctx, launch, generation, chat, root, limits) }})
}

// composeHandoff builds this backend's handoff owner and its retirement, then
// opens the journal through the owner's rule and keeps the history origin of a
// consumed predecessor. The repository is kept from its construction, so a
// later failure still closes it.
func (r *NativeRuntime) composeHandoff(ctx context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], generation string, chat profile.Root, root chatrepo.Root, limits chatrepo.Limits) error {
	roots := handoffrepo.RootsOf(launch.Profile, chat, chathandoff.RecordValidator{})
	var err error
	r.handoffRepo, err = handoffrepo.New(ctx, roots)
	if err != nil {
		return err
	}
	owner, err := chathandoff.New(r.handoffRepo)
	if err != nil {
		return err
	}
	binding := handoff.Binding{ProfileID: roots.ProfileID, BackendGeneration: generation, BuildID: r.buildID, HostLifetimeID: launch.HostLifetimeID, ChildLaunchID: launch.ChildLaunchID, ParentRoot: roots.Parent.Identity, ChatRoot: roots.Chat.Identity}
	r.composeRetirement(owner, binding)
	journal := &chatrepo.Opening{Root: root, Limits: limits}
	opened, err := owner.Open(ctx, chathandoff.OpenCommand{Mode: repo.StoreMode(launch.StoreMode), Binding: binding, PreviousHostDrainConfirmed: launch.PreviousHostDrainConfirmed, NewAttempt: desktop.NewID, Journal: journal})
	if err != nil {
		return err
	}
	r.historyOrigin, r.journal = opened.History, journal.Journal
	return nil
}

// composeChat builds the browser exchange, result store, lifecycle service and
// conversation ingress, in the order NewNativeRuntime always built them. The
// caller owns the journal, the scope, the peer identity and the store mode.
func (r *NativeRuntime) composeChat(ctx, lifetime context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], chat profile.Root, scope journal.Scope, peer wire.Context, resultsMode string) error {
	var err error
	r.browser, err = browserdesktop.New(lifetime, peer)
	if err != nil {
		return err
	}
	physical, err := browser.New(lifetime, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, r.browser, systemclock.System{})
	if err != nil {
		return err
	}
	r.results, err = result.NewNative(ctx, lifetime, result.Root{Path: chat.Path, ProfileID: chat.ProfileID, Identity: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}}, scope, result.TextLimits(), resultsMode)
	if err != nil {
		return err
	}
	r.chat, err = chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: r.journal, Browser: physical, Results: r.results, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
	if err != nil {
		return err
	}
	r.conversations, err = NewChatIngress(conversation.New(r.chat), peer, launch.OwnerID)
	return err
}

// composeHistory builds the reader authority that every historical Chat read
// and the retired archive share, the reader Chat selects for this start and the
// archive over the profile root.
func (r *NativeRuntime) composeHistory(lifetime context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], scope journal.Scope, chat profile.Root) error {
	return chathandoff.ComposeHistory(chathandoff.HistorySelection{
		Retiring: r.retirement != nil, Fresh: r.fresh != nil, StoreMode: repo.StoreMode(launch.StoreMode),
		Authority: func() (err error) {
			r.historyAuthority, err = chathistory.New(lifetime, capability.HistoryReadScope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration, OwnerID: launch.OwnerID}, gate.New(), func() error {
				_, _, err := r.profile.Roots()
				return err
			})
			return err
		},
		Empty: func() (err error) {
			r.history, err = chathandoff.NewEmptyHistoryReader(scope, r.historyAuthority)
			return err
		},
		Recorded: func() (err error) {
			r.history, err = chathandoff.NewHistoryReader(r.historyOrigin, chathandoff.HistoryDependencies{Authority: r.historyAuthority, Results: r.results, ResultBytesLimit: chatlifecycle.OutputBytesLimit})
			return err
		},
		Archive: func() (err error) {
			r.retiredArchive, err = chatarchive.New(scope, chatarchive.Dependencies{Authority: r.historyAuthority, Store: result.NewRetiredArchive(result.Root{Path: launch.Profile.Root, ProfileID: scope.ProfileID, Identity: journal.Root{Device: launch.Profile.Device, Inode: launch.Profile.Inode, OwnerUID: chat.OwnerUID}})})
			return err
		},
	})
}

// ChatIngress is the desktop surface of one Chat owner: the conversation
// adapter, which owns the handle registry, and the caller-tool ingress over it.
type ChatIngress struct {
	*turndesktop.Ingress
	caller *turndesktop.Caller
}

func NewChatIngress(facade *conversation.Facade, peer wire.Context, owner string) (*ChatIngress, error) {
	consents := consent.New(model.Browser{})
	starts := start.New(start.Dependencies{
		Resolver: selection.Resolver{Digests: intent.SHA256{}},
		Owners:   approval.Owners{Gate: func() domainowner.Gate { return gate.New() }},
		Consent:  consents,
		NewID:    desktop.NewID,
	})
	conversations, err := turndesktop.New(turndesktop.Config{Facade: facade, Peer: peer, Owner: owner, Starts: starts, Consent: consents, Clock: systemclock.System{}})
	if err != nil {
		return nil, err
	}
	return &ChatIngress{Ingress: conversations, caller: turndesktop.NewCaller(conversations, sse.Encode)}, nil
}

// Methods adds the caller-tool methods to the conversation methods.
func (s *ChatIngress) Methods() map[string]desktop.Method {
	methods := s.caller.Methods()
	maps.Copy(methods, s.Ingress.Methods())
	return methods
}

func intentChat(facade *conversation.Facade, retain intentpeer.Retain) *intentpeer.Chat {
	return intentpeer.New(facade, retain, func() conversation.AccountGate { return gate.New() })
}

// shareChat installs the one Chat facade and turn registry the read intents
// promote into, before the first admission.
func (s *ComputerIngress) shareChat(chat *ChatIngress) error {
	_, err := s.intents.Share(context.Background(), intentsvc.ShareCommand{Chat: intentChat(chat.Facade(), func(id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) (string, conversation.Binding) {
		h := chat.Retain(id, binding, live, beforeSend)
		return h.ID, h.Binding
	})})
	return err
}

func intentCatalogue(policy wire.ChatModelPolicy, profiles []wire.ChatBrowserModelProfile) (computerpeer.IntentCatalogue, error) {
	return intentpeer.Catalogue(conversation.NewModelCatalogues(intent.SHA256{}).Read(turndesktop.CataloguePolicy(policy, profiles)))
}

// NewChatComputerIngress serves the one existing Chat/Computer join to the Chat
// host. The join owns neither an executor nor a queue.
func NewChatComputerIngress(chat *ChatIngress, computer *ComputerIngress) (*relaydesktop.Adapter, error) {
	return newChatComputerIngress(chat, computer, computercapability.RelayMutations{})
}

// newChatComputerIngress builds the relay over the Chat turn registry and
// serves it to the Chat host.
func newChatComputerIngress(chat *ChatIngress, computer *ComputerIngress, mutations computercapability.RelayMutations) (*relaydesktop.Adapter, error) {
	if err := connectordesktop.Owned(chat != nil, computer != nil); err != nil {
		return nil, err
	}
	host := relaydesktop.Host{Facade: chat.Facade() != nil, Peer: chat.Peer(), Owner: chat.Owner()}
	if err := host.Serves(computer.peer, computer.ownerID); err != nil {
		return nil, err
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
	return relaydesktop.New(owner, chat.Peer()), nil
}
