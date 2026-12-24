package container

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	chatarchive "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/check"
	chatsaved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chathistory "github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	chatoperation "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chatread "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	chatsession "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	chattask "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	conversationct "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	archivedesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/archive"
	browserdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/browser"
	contextdesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/continuity"
	"github.com/legrch/farol/apps/engine/modules/chat/desktop/conversation"
	routedesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/route"
	sessiondesktop "github.com/legrch/farol/apps/engine/modules/chat/desktop/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/native/fresh"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/command/launch"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	custodydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/custody"
	folderdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/folder"
	memberdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/lifecycle"
	policydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	relaydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/relay"
	settingsdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/settings"
	tunneldesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/tunnel"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	updatedesktop "github.com/legrch/farol/apps/engine/modules/release/desktop/update"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/desktop/delegation"
	handoffdesktop "github.com/legrch/farol/apps/engine/modules/task/desktop/handoff"
	taskregistry "github.com/legrch/farol/apps/engine/modules/task/desktop/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// nativeRuntime is the composed serve of one launch: the build that runs it, its
// lifetime and the record of what it owns.
type nativeRuntime struct {
	buildID  string
	lifetime desktoplifetime.Lifetime
	owners
}

// owners is what Close, the retirement freeze, Methods or a request reads. The
// start records an owner here as soon as it exists, so a later failure releases
// it.
type owners struct {
	browser                  *browserdesktop.Exchange
	conversations            *ChatIngress
	chatComputer             *relaydesktop.Adapter
	results                  *result.Native
	profile                  *profile.Qualified
	store                    *accessrepo.Store
	journal                  *chatrepo.Repository
	chat                     *chatlifecycle.Service
	ingress                  *ComputerIngress
	connector                *connectordesktop.Connector
	mutations                *settingsdesktop.Owner
	settingsDelivery         *delivery.Delivery
	document                 *policydesktop.Document
	measured                 *policydesktop.Measured
	custody                  custodydesktop.Calls
	folders                  *folderdesktop.Wire
	tunnel                   *tunneldesktop.Adapter
	mutationStore            *mutationrepo.Repository
	stageOwner               *stageinfra.Owner
	handoffRepo              *handoffrepo.Repository
	historyOrigin            *chathandoff.HistoryOrigin
	retirement               *chathandoff.Retirement
	fresh                    *fresh.Session
	session                  *chatsession.Service
	historicalProcessUnknown bool
	historyAuthority         *chathistory.Authority
	history                  *chathandoff.HistoryReader
	retiredArchive           *chatarchive.Service
	codexRead                *selection.Service
	handoff                  *handoffdesktop.Ingress
	liveTasks                *registry.Service
	operations               *chatoperation.Service
	support                  func() map[string]envelope.Method // the support report over the connector's log
	savedChat                *chatsaved.Service
	prepared                 *chattask.Service
	checks                   *check.Service
	reads                    *chatread.Service
	turns                    *routedesktop.Turns
	contexts                 *contextdesktop.Adapter
	updates                  *updatedesktop.Adapter
	launch                   launchOwners
	connectionOwners
}

// NewNativeRuntime composes the native application of one checked launch over
// its qualified profile, under the build that runs it. A failed composition
// closes everything it built.
func NewNativeRuntime(ctx context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], generation, buildID string) (*nativeRuntime, error) {
	if err := launch.Check(ctx, generation, envelope.ValidID); err != nil {
		return nil, err
	}
	if err := recoverynative.RefusePending(launch.Profile); err != nil {
		return nil, err
	}
	qualified, err := profile.Qualify(launch.Profile)
	if err != nil {
		return nil, err
	}
	runtime := &nativeRuntime{buildID: buildID, owners: owners{profile: qualified}, lifetime: desktoplifetime.NewLifetime(ctx)}
	if err := runtime.start(ctx, launch, generation); err != nil {
		return nil, errors.Join(err, runtime.Close())
	}
	return runtime, nil
}

// start runs the serve start in the order custody requires. A step opens a
// resource, verifies, wires, starts work or connects two parts; what a step
// opened is in owners before the next step that can fail. The areas exist only
// while this runs.
func (r *nativeRuntime) start(ctx context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], generation string) error {
	// wire: the owners of the launch root that the connector and the context
	// owner share.
	err := launch.State(r.openLaunchRoot)
	if err != nil {
		return err
	}
	// verify: a fresh session goes past an inherited Stop of the launch root
	// before anything below creates a thing, and holds it until all of it ran.
	return r.begin(ctx, memberdesktop.Earlier{Fresh: launch.StartupMode == "fresh", Drained: launch.PreviousHostDrainConfirmed, Stop: r.settleStop}, func(ctx context.Context) error {
		lifetime := r.lifetime.Context()
		scope := journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: generation}
		peer := wire.Context{ProfileId: launch.Profile.ProfileID, BackendGeneration: generation}
		stores := &storageArea{buildID: r.buildID, generation: generation, launch: launch, owned: &r.owners}
		chats := &chatArea{lifetime: lifetime, launch: launch, scope: scope, peer: peer, stores: stores, owned: &r.owners,
			drain: r.drainSession, freeze: r.freezeForRetirement, release: r.closeCodexRead}
		computers := &computerArea{lifetime: lifetime, buildID: r.buildID, launch: launch, peer: peer, stores: stores, owned: &r.owners}
		settings := &settingsArea{lifetime: lifetime, launch: launch, peer: peer, stores: stores, computers: computers, owned: &r.owners}
		tasks := &taskArea{lifetime: lifetime, owned: &r.owners}

		// verify: the profile roots.
		stores.computer, stores.chat, err = r.profile.Roots()
		if err != nil {
			return err
		}
		// open: the Access Store.
		r.store, err = accessrepo.OpenMode(ctx, launch.StoreMode, stores.computer.Path, stores.binding(), accessrepo.Clock{})
		if err != nil {
			return err
		}
		// open: the claim of a fresh session, which selects Chat's root.
		r.fresh, stores.chat, err = fresh.Start(ctx, launch.StartupMode, stores.chat, generation)
		if err != nil {
			return err
		}
		// wire: the close of a fresh session.
		r.session = chats.session()
		// open: the Chat journal, over its handoff when this launch has one.
		err = stores.openJournal(ctx, chats)
		if err != nil {
			return err
		}
		// verify: the profile roots, again.
		if _, _, err := r.profile.Roots(); err != nil {
			return err
		}
		// wire: the browser exchange and Chat's browser over it.
		r.browser, err = chats.exchange()
		if err != nil {
			return err
		}
		physical, err := chats.physical()
		if err != nil {
			return err
		}
		// open: the result store.
		r.results, err = chats.openResults(ctx)
		if err != nil {
			return err
		}
		// start: the Chat lifecycle, which opens its journal.
		r.chat, err = chats.startLifecycle(ctx, physical)
		if err != nil {
			return err
		}
		// wire: the conversation ingress.
		r.conversations, err = chats.conversations()
		if err != nil {
			return err
		}
		// verify: the file policies.
		computers.files, err = computers.readPolicies()
		if err != nil {
			return err
		}
		// wire: Computer's ingress and connector, and the facts the desktop pushes.
		r.desktopFacts, r.slot = newAdmissions(new(releaseArea).images())
		r.ingress, err = computers.ingress()
		if err != nil {
			return err
		}
		r.connector, err = computers.connector()
		if err != nil {
			return err
		}
		// connect: the Stop and connection check owners and the one Chat/Computer
		// join, which shares Chat with the read intents.
		r.ingress.stopOwner = computers.stopOwner()
		r.ingress.checkOwner = computers.checkOwner()
		r.chatComputer, err = NewChatComputerIngress(r.conversations, r.ingress)
		if err != nil {
			return err
		}
		// open: the settings document, its mutation route and the folder commands.
		err = r.openSettings(ctx, settings)
		if err != nil {
			return err
		}
		// wire: Chat's history, when this start serves one.
		err = chats.openHistory()
		if err != nil {
			return err
		}
		// wire and connect: the selected Codex read and its offer to the connector,
		// when the launch selected one.
		launch.CodexRead.Compose(func(read delegation.ReadLaunch) {
			tasks.compose(r, read)
		})
		// wire: the owner of the live tasks. Nothing is opened until the host asks.
		// wire: with the Route B turns, which write nothing before an admission.
		r.liveTasks, r.turns, r.contexts, err = liveTurns(tasks, launch.State, r.buildID, r.launch.fences)
		if err != nil {
			return err
		}
		// wire: the ledger of one-shot ChatGPT operations and the owners beside it.
		err = r.openOperations(launch.State, r.buildID)
		if err != nil {
			return err
		}
		// wire: the installed updater. Nothing runs until the host opens it.
		r.updates = new(releaseArea).updates()
		// verify: a fresh session still holds its claim.
		return r.fresh.Reverify()
	})
}

// Close releases only this lifetime's descriptors once. It neither unlinks a
// journal claim nor qualifies clean retirement. EOF/exit alone cannot authorize
// reopen, admission restoration, a new root or recovery of an unknown publication.
// Previous-session successors retain their receipt/ACK/terminal requirements.
// Fresh admission qualifies new owners separately and never reopens this session.
// The order spans Task, Computer and Chat, so it stays with the runtime.
func (r *nativeRuntime) Close() error { return desktoplifetime.Owned(r, (*nativeRuntime).release)() }

func (r *nativeRuntime) release() error {
	closed := r.lifetime.Close(
		func() error { r.historyAuthority.Close(); return nil },
		r.lifetime.Cancel,
		// Nothing is started or checked by itself any more.
		desktoplifetime.Owned(r.connection, closeConnection),
		desktoplifetime.Owned(r.document, (*policydesktop.Document).Retire),
		// The updater ends its channel to the desktop and drains, so no effect
		// of it leaves a closing core. An abandoned write makes this close fail.
		desktoplifetime.Owned(r.updates, (*updatedesktop.Adapter).Shutdown),
		// Close admission under the ledger lock before joining native and terminal work.
		desktoplifetime.Owned(r.mutations, (*settingsdesktop.Owner).StopSelfTest),
		desktoplifetime.Owned(r.stageOwner, (*stageinfra.Owner).Close),
		desktoplifetime.Owned(r.mutations, (*settingsdesktop.Owner).JoinSelfTest),
		r.closeCodexRead,
		desktoplifetime.Owned(r.ingress, func(s *ComputerIngress) error {
			_, err := s.root.Withdraw(context.Background(), publication.WithdrawCommand{})
			return err
		}),
		desktoplifetime.Owned(r.connector, (*connectordesktop.Connector).Shutdown),
		// The desktop is gone: a drain it held is given up.
		desktoplifetime.Owned(r.launch.pipe, (*memberdesktop.Pipe).Close),
		desktoplifetime.Owned(r.mutations, (*settingsdesktop.Owner).JoinCollectors),
		desktoplifetime.Owned(r.chat, func(s *chatlifecycle.Service) error {
			_, err := s.FreezeAdmissions(context.Background(), chatlifecycle.FreezeAdmissionsCommand{})
			return err
		}),
		// The turns and the live tasks are given up once everything that works in
		// this run is joined, and before the claim and the profile, which a
		// successor takes first: it then finds them free.
		sealContexts(r.contexts), CloseTasks(r.turns, r.liveTasks),
		desktoplifetime.Owned(r.results, (*result.Native).Close),
		desktoplifetime.Owned(r.journal, (*chatrepo.Repository).Close),
		r.handOver,
		desktoplifetime.Owned(r.profile, (*profile.Qualified).Close),
	)
	r.connector.Stopped(closed) // Last: how the stop the closing flush began ended.
	return closed
}

// freezeForRetirement joins and freezes every owner of this runtime, in the one
// order retirement and a fresh-session close share, and returns Chat's clean
// retirement. The order spans Task, Computer and Chat, so it stays with the
// runtime lifetime. The first failed step ends it. The installed updater takes
// no step: the desktop may still be answering the restart or the Quit that
// freezes this runtime, closing it would issue an effect, and it holds nothing a
// successor reads.
func (r *nativeRuntime) freezeForRetirement(ctx context.Context) (repo.CleanRetirement, error) {
	// Task's original selected read/client and every read handler must be
	// joined before Chat retirement can snapshot or publish any receipt.
	if err := r.closeOwnWork(); err != nil {
		return nil, err
	}
	// Join all original publication/admission IO, then permanently close that
	// existing owner before any retirement snapshot. Later negative withdrawal
	// for the Settings pump remains possible, never publication.
	if err := r.ingress.freezeForRetirement(ctx); err != nil {
		return nil, err
	}
	// Close the reader before any retirement IO. This releases its gate before
	// Capture takes the handoff gate; no reverse lock ordering.
	r.historyAuthority.Close()
	if _, err := r.settingsDelivery.FreezeForRetirement(ctx, delivery.FreezeForRetirementCommand{}); err != nil {
		return nil, err
	}
	if err := r.connector.DrainProcesses(ctx); err != nil {
		return nil, err
	}
	if err := r.mutations.Retire(); err != nil {
		return nil, err
	}
	// No turn writes after this, or nothing is retired.
	if err := sealWriters(ctx, r.turns, r.contexts); err != nil {
		return nil, err
	}
	if _, err := r.chat.FreezeAdmissions(ctx, chatlifecycle.FreezeAdmissionsCommand{}); err != nil {
		return nil, err
	}
	retired, err := r.chat.Retire(ctx, chatlifecycle.RetireCommand{})
	if err != nil {
		return nil, err
	}
	if err := r.browser.QuiescePolling(); err != nil {
		return nil, err
	}
	retireDocument := desktoplifetime.Owned(r.document, (*policydesktop.Document).Retire)
	if err := retireDocument(); err != nil {
		return nil, err
	}
	return retired.Retirement, nil
}

// Methods is the runtime's whole method set, offered only while it is open and
// holds every owner the set needs.
func (r *nativeRuntime) Methods() (map[string]envelope.Method, error) {
	return launchcommand.Offer(r, (*nativeRuntime).ready, (*nativeRuntime).methods)
}

func (r *nativeRuntime) ready() bool {
	return !r.lifetime.Closed() && r.ingress != nil && r.browser != nil && r.conversations != nil && r.chatComputer != nil
}

func (r *nativeRuntime) methods() (map[string]envelope.Method, error) {
	// Every set is conflict-checked against every other, history and the retired
	// archive included. The owner engine is reachable only through Go delivery
	// policy: there is no second public edit/ACK path around durable pending
	// publication.
	merged, err := envelope.Merge(append(r.oneShots(),
		envelope.When(r.history != nil, func() map[string]envelope.Method { return conversation.Methods(conversationct.NewHistory(r.history)) }),
		envelope.When(r.retiredArchive != nil, func() map[string]envelope.Method { return archivedesktop.Methods(r.retiredArchive) }),
		envelope.When(r.launch.pipe != nil, r.launch.pipe.Methods), r.ingress.Methods(), r.handoff.OwnerMethods(), taskregistry.Methods(r.liveTasks), r.turns.Methods(), r.contexts.Methods(), envelope.When(r.connector != nil, func() map[string]envelope.Method {
			return r.ingress.selfTest(r.connector).Beside(r.connector.Methods())
		}), r.browser.Methods(), r.conversations.Methods(), r.chatComputer.Methods(),
		envelope.When(r.retirement != nil, r.retirementMethods),
		envelope.When(r.fresh != nil, r.freshSessionMethods),
		envelope.When(r.document != nil, func() map[string]envelope.Method { return r.document.Methods() }), envelope.When(r.document != nil && r.support != nil, r.support),
		envelope.When(r.custody.Custody != nil, r.custody.Methods),
		envelope.When(r.folders != nil, func() map[string]envelope.Method { return r.folders.Methods() }),
		envelope.When(r.updates != nil, func() map[string]envelope.Method { return r.updates.Methods() }),
		r.factsMethods(), envelope.When(r.connection != nil, r.authority.Methods), envelope.When(r.connection != nil, r.connecting.Methods))...,
	)
	if err != nil {
		return nil, errors.New("native_method_conflict")
	}
	admitted := sessiondesktop.Admitted(r.lifetime.Closed, r.fresh)
	return envelope.GuardWhen(r.fresh != nil, merged, admitted, sessiondesktop.Unconfirmed), nil
}
