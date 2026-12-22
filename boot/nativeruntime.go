package boot

import (
	"context"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatport "github.com/legrch/farol/modules/chat/app/port"
	chatarchive "github.com/legrch/farol/modules/chat/app/services/archive"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chathistory "github.com/legrch/farol/modules/chat/app/services/history"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	chatsession "github.com/legrch/farol/modules/chat/app/services/session"
	conversationct "github.com/legrch/farol/modules/chat/contracts/conversation"
	archivedesktop "github.com/legrch/farol/modules/chat/desktop/archive"
	browserdesktop "github.com/legrch/farol/modules/chat/desktop/browser"
	"github.com/legrch/farol/modules/chat/desktop/conversation"
	retirementdesktop "github.com/legrch/farol/modules/chat/desktop/retirement"
	sessiondesktop "github.com/legrch/farol/modules/chat/desktop/session"
	"github.com/legrch/farol/modules/chat/infra/native/fresh"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/modules/chat/infra/results"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	launchcommand "github.com/legrch/farol/modules/computer/command/launch"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	relaydesktop "github.com/legrch/farol/modules/computer/desktop/relay"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	nativeboot "github.com/legrch/farol/modules/computer/infra/boot"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"
	"github.com/legrch/farol/modules/task/app/services/selection"
	"github.com/legrch/farol/modules/task/contracts/selectedthread"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/transport/desktop"
)

// NativeLaunch is the trusted launch with the Task and Shell selections it carries.
type NativeLaunch = launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]

type NativeRuntime struct {
	lifetime                 desktop.Lifetime
	browser                  *browserdesktop.Exchange
	conversations            *ChatIngress
	chatComputer             *relaydesktop.Adapter
	results                  *results.Native
	profile                  *QualifiedProfile
	store                    *accessrepo.Store
	journal                  *chatrepo.Repository
	chat                     *chatlifecycle.Service
	ingress                  *ComputerIngress
	connector                *connectordesktop.Connector
	mutations                *settingsdesktop.Owner
	settingsDelivery         *delivery.Delivery
	settingsStore            *settingsdesktop.Exchange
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
}

func NewNativeRuntime(ctx context.Context, launch NativeLaunch, generation string) (*NativeRuntime, error) {
	if err := launch.Check(ctx, generation, desktop.ValidID); err != nil {
		return nil, err
	}
	if err := recoverynative.RefusePending(launch.Profile); err != nil {
		return nil, err
	}
	qualified, err := QualifyProfile(launch.Profile)
	if err != nil {
		return nil, err
	}
	runtime := &NativeRuntime{profile: qualified, lifetime: desktop.NewLifetime(ctx)}
	lifetime := runtime.lifetime.Context()
	fail := func(err error) (*NativeRuntime, error) { return nil, errors.Join(err, runtime.Close()) }
	computer, chat, err := qualified.Roots()
	if err != nil {
		return fail(err)
	}
	binding := accessrepo.Binding{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID}
	if launch.StoreMode == "create" {
		runtime.store, err = accessrepo.Create(computer.Path, binding, accessrepo.Clock{})
	} else {
		runtime.store, err = accessrepo.Open(computer.Path, binding, accessrepo.Clock{})
	}
	if err != nil {
		return fail(err)
	}
	if launch.StartupMode == "fresh" {
		runtime.fresh, err = fresh.Acquire(ctx, chat, generation)
		if err != nil {
			return fail(err)
		}
		runtime.composeSession()
		chat = runtime.fresh.Root()
	}
	journalRoot := chatrepo.Root{Path: chat.Path, ProfileID: chat.ProfileID, Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	limits := chatrepo.Limits{Bytes: 1048576, Records: 4096}
	if launch.StartupMode == "fresh" {
		runtime.journal, err = chatrepo.New(ctx, journalRoot, limits)
	} else if launch.HostLifetimeID != "" {
		err = runtime.composeHandoff(ctx, launch, generation, chat, journalRoot, limits)
	} else {
		// Legacy/test launch without an exact host lifetime can create only the
		// original strict owner. It receives no retirement or successor capability.
		runtime.journal, err = chatrepo.New(ctx, journalRoot, limits)
	}
	if err != nil {
		return fail(err)
	}
	if _, _, err := qualified.Roots(); err != nil {
		return fail(err)
	}
	scope := chatport.JournalScope{ProfileID: launch.Profile.ProfileID, BackendGeneration: generation}
	peer := wire.Context{ProfileId: launch.Profile.ProfileID, BackendGeneration: generation}
	resultsMode := launch.StoreMode
	if runtime.fresh != nil {
		resultsMode = "create"
	}
	err = runtime.composeChat(ctx, lifetime, launch, chat, scope, peer, resultsMode)
	if err != nil {
		return fail(err)
	}
	fileOwners, err := filesystem.NewPolicies(launch.Home, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode))
	if err != nil {
		return fail(err)
	}
	runtime.ingress, err = newComputerIngress(runtime.store, runtime.chat, fileOwners, wire.Context{ProfileId: launch.Profile.ProfileID, BackendGeneration: generation}, launch.OwnerID, launch.ComputerID)
	if err != nil {
		return fail(err)
	}
	connectorJournal, err := accessrepo.NewConnectorJournal(runtime.store)
	if err != nil {
		return fail(err)
	}
	runtime.connector, err = newComputerConnector(lifetime, runtime.ingress, connectorJournal, accessrepo.Clock{}, func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (computerport.ConnectorTransport, error) {
		listener, err := desktop.StartConnector(ctx, binding, methods)
		return connectordesktop.NewListener(listener), err
	}, runtime.store, runtime.store)
	if err != nil {
		return fail(err)
	}
	// Root-selected Go owner and native boot reader. No renderer can construct
	// a Stop admission; an unqualified empty host lifetime fails closed.
	runtime.ingress.stopOwner = connectorsvc.NewOriginalStopOwner(
		runtime.store, nativeboot.New(), runtime.connector,
		connectorsvc.StopScope{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID,
			ComputerID: launch.ComputerID, BackendGeneration: generation,
			HostLifetimeID: launch.HostLifetimeID},
	)
	// One Go owner for the explicitly clicked connection check. It shares
	// the existing Access Store lifetime lock and native connector instance;
	// no startup/browser Send is performed by composition.
	runtime.ingress.checkOwner = connectorsvc.NewConnectionCheckOwner(
		runtime.store, runtime.connector, connectorsvc.ConnectionCheckScope{
			ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID,
			ComputerID: launch.ComputerID,
		},
	)
	runtime.chatComputer, err = NewChatComputerIngress(runtime.conversations, runtime.ingress)
	if err != nil {
		return fail(err)
	}
	if launch.SettingsMutations {
		runtime.mutationStore, err = mutationrepo.New(ctx, mutationrepo.Root{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID})
		if err != nil {
			return fail(err)
		}
		if runtime.fresh != nil {
			runtime.historicalProcessUnknown, err = runtime.mutationStore.InspectFreshProcesses(ctx, mutationrepo.SettledSelection{OwnerID: launch.OwnerID, ProfileID: launch.Profile.ProfileID, ComputerID: launch.ComputerID})
			if err != nil {
				return fail(errors.Join(errors.New("FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED"), err))
			}
		}
		// The baseline is captured under the original writer before any runtime
		// methods are exposed. Failure withholds only the optional self-test.
		stageBaseline, stageErr := runtime.mutationStore.InspectStagingProcesses(ctx, mutationrepo.SettledSelection{OwnerID: launch.OwnerID, ProfileID: launch.Profile.ProfileID, ComputerID: launch.ComputerID})
		if stageErr != nil {
			stageBaseline = false
		}
		runtime.stageOwner, err = stageinfra.New(qualified.retained())
		if err != nil {
			return fail(err)
		}
		runtime.mutations, err = settingsMutations(runtime.ingress, computerport.RelayMutations{Repository: runtime.mutationStore, Native: fileOwners, Digester: filesystem.Digester{}})
		if err != nil {
			return fail(err)
		}
		_, _ = runtime.mutations.SelfTest.Configure(context.Background(), selftestsvc.ConfigureCommand{Baseline: stageBaseline, Owner: runtime.stageOwner, Lifetime: lifetime})
		runtime.settingsStore, err = settingsdesktop.NewExchange(lifetime, peer)
		if err != nil {
			return fail(err)
		}
		runtime.settingsDelivery, err = runtime.mutations.Delivery(runtime.settingsStore)
		if err != nil {
			return fail(err)
		}
		if _, _, err := qualified.Roots(); err != nil {
			return fail(err)
		}
		// External MCP and Settings share the same mutation journal, native owner,
		// retained attempt map and retirement fence. No second executor is opened.
		runtime.ingress.mutations = runtime.mutations
		if launch.Shell != nil {
			// Unsupported or changed native support withholds only Shell. The
			// established file Computer keeps its own independently valid route.
			factory, shellErr := shellinfra.New(lifetime, *launch.Shell, accessrepo.Clock{}, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode), desktop.ValidID)
			if shellErr == nil {
				runtime.ingress.processes = factory.Select
			}
		}
	}
	if runtime.retirement != nil || runtime.fresh != nil {
		err = runtime.composeHistoryAuthority(lifetime, launch, scope, qualified)
		if err != nil {
			return fail(err)
		}
		if launch.StoreMode == "create" || runtime.fresh != nil {
			err = runtime.composeEmptyHistory(scope)
		} else {
			err = runtime.composeRecordedHistory()
		}
		if err != nil {
			return fail(err)
		}
		err = runtime.composeRetiredArchive(launch, scope, chat)
		if err != nil {
			return fail(err)
		}
	}
	if launch.CodexRead != nil {
		runtime.selectNativeCodexRead(lifetime, *launch.CodexRead)
		runtime.ingress.codexRead = selectedRead(launch.CodexRead.HostID, selectedthread.ReaderFunc(runtime.ReadSelectedCodex))
	}
	if runtime.fresh != nil {
		if err := runtime.fresh.Verify(); err != nil {
			return fail(err)
		}
	}
	return runtime, nil
}

// Close releases only this lifetime's descriptors once. It neither unlinks a
// journal claim nor qualifies clean retirement. EOF/exit alone cannot authorize
// reopen, admission restoration, a new root or recovery of an unknown publication.
// Previous-session successors retain their receipt/ACK/terminal requirements.
// Fresh admission qualifies new owners separately and never reopens this session.
// The order spans Task, Computer and Chat, so it stays with the runtime.
func (r *NativeRuntime) Close() error {
	if r == nil {
		return nil
	}
	return r.lifetime.Close(
		func() error { r.historyAuthority.Close(); return nil },
		r.lifetime.Cancel,
		// Close admission under the ledger lock before joining native and terminal work.
		desktop.Owned(r.mutations, (*settingsdesktop.Owner).StopSelfTest),
		desktop.Owned(r.stageOwner, (*stageinfra.Owner).Close),
		desktop.Owned(r.mutations, (*settingsdesktop.Owner).JoinSelfTest),
		r.closeCodexRead,
		desktop.Owned(r.ingress, func(s *ComputerIngress) error {
			_, err := s.root.Withdraw(context.Background(), publication.WithdrawCommand{})
			return err
		}),
		desktop.Owned(r.connector, (*connectordesktop.Connector).Shutdown),
		desktop.Owned(r.mutations, (*settingsdesktop.Owner).JoinCollectors),
		desktop.Owned(r.chat, func(s *chatlifecycle.Service) error {
			_, err := s.FreezeAdmissions(context.Background(), chatlifecycle.FreezeAdmissionsCommand{})
			return err
		}),
		desktop.Owned(r.results, (*results.Native).Close),
		desktop.Owned(r.journal, (*chatrepo.Repository).Close),
		desktop.Owned(r.store, (*accessrepo.Store).Close),
		desktop.Owned(r.mutationStore, (*mutationrepo.Repository).Close),
		desktop.Owned(r.handoffRepo, (*handoffrepo.Repository).Close),
		desktop.Owned(r.fresh, (*fresh.Session).Close),
		desktop.Owned(r.profile, (*QualifiedProfile).Close),
	)
}

// freezeForRetirement joins and freezes every owner of this runtime, in the one
// order retirement and a fresh-session close share, and returns Chat's clean
// retirement. The order spans Task, Computer and Chat, so it stays with the
// runtime lifetime. The first failed step ends it.
func (r *NativeRuntime) freezeForRetirement(ctx context.Context) (chatport.CleanRetirement, error) {
	// Task's original selected read/client and every read handler must be
	// joined before Chat retirement can snapshot or publish any receipt.
	if err := r.closeCodexRead(); err != nil {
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
	if _, err := r.chat.FreezeAdmissions(ctx, chatlifecycle.FreezeAdmissionsCommand{}); err != nil {
		return nil, err
	}
	origin, err := r.chat.Retire(ctx)
	if err != nil {
		return nil, err
	}
	if err := r.browser.QuiescePolling(); err != nil {
		return nil, err
	}
	quiesceSettings := desktop.Owned(r.settingsStore, (*settingsdesktop.Exchange).QuiescePolling)
	if err := quiesceSettings(); err != nil {
		return nil, err
	}
	return origin, nil
}

// drainSession is the same sequence for a fresh session, which publishes no
// receipt of its retirement.
func (r *NativeRuntime) drainSession(ctx context.Context) error {
	_, err := r.freezeForRetirement(ctx)
	return err
}

func (r *NativeRuntime) retirementMethods() map[string]desktop.Method {
	return retirementdesktop.Methods(r.retirement)
}

func (r *NativeRuntime) freshSessionMethods() map[string]desktop.Method {
	return sessiondesktop.Methods(r.session, r.historicalProcessUnknown)
}

func (r *NativeRuntime) Methods() (map[string]desktop.Method, error) {
	if r == nil || r.lifetime.Closed() || r.ingress == nil || r.browser == nil || r.conversations == nil || r.chatComputer == nil {
		return nil, errors.New("native_runtime_unavailable")
	}
	// Every set is conflict-checked against every other, history and the retired
	// archive included. The owner engine is reachable only through Go delivery
	// policy: there is no second public edit/ACK path around durable pending
	// publication.
	merged, err := desktop.Merge(
		desktop.When(r.history != nil, func() map[string]desktop.Method { return conversation.Methods(conversationct.NewHistory(r.history)) }),
		desktop.When(r.retiredArchive != nil, func() map[string]desktop.Method { return archivedesktop.Methods(r.retiredArchive) }),
		r.ingress.Methods(), desktop.When(r.connector != nil, func() map[string]desktop.Method { return r.ingress.selfTest(r.connector).Beside(r.connector.Methods()) }), r.browser.Methods(), r.conversations.Methods(), r.chatComputer.Methods(),
		desktop.When(r.retirement != nil, r.retirementMethods),
		desktop.When(r.fresh != nil, r.freshSessionMethods),
		desktop.When(r.settingsDelivery != nil, func() map[string]desktop.Method { return settingsdesktop.Delivery{Owner: r.settingsDelivery}.Methods() }),
		desktop.When(r.settingsDelivery != nil, func() map[string]desktop.Method { return r.settingsStore.Methods() }),
	)
	if err != nil {
		return nil, errors.New("native_method_conflict")
	}
	admitted := sessiondesktop.Admitted(r.lifetime.Closed, r.fresh)
	return desktop.GuardWhen(r.fresh != nil, merged, admitted, sessiondesktop.Unconfirmed), nil
}
