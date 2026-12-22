package boot

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	conversationct "github.com/legrch/farol/modules/chat/contracts/conversation"
	browserdesktop "github.com/legrch/farol/modules/chat/desktop/browser"
	"github.com/legrch/farol/modules/chat/infra/native/fresh"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
	"github.com/legrch/farol/modules/chat/infra/results"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/transport/desktop"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatport "github.com/legrch/farol/modules/chat/app/port"
	chatarchive "github.com/legrch/farol/modules/chat/app/services/archive"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chathistory "github.com/legrch/farol/modules/chat/app/services/history"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	archivedesktop "github.com/legrch/farol/modules/chat/desktop/archive"
	"github.com/legrch/farol/modules/chat/desktop/conversation"
	sessiondesktop "github.com/legrch/farol/modules/chat/desktop/session"
	chatrepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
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
)

// NativeLaunch is supplied by the trusted desktop launcher. The explicit create
// mode belongs only to known first provisioning; open never falls back to create.
// Root qualification owns no approval or live membership. HOME is independent
// from the physical profile and selects only the already trusted filesystem port.
type NativeLaunch struct {
	Profile                   ProfileBinding
	OwnerID, ComputerID, Home string
	StoreMode                 string
	// Recovery is an explicit existing-store route, never a constructor fallback.
	StartupMode                   string
	HostLifetimeID, ChildLaunchID string
	PreviousHostDrainConfirmed    bool
	SettingsMutations             bool
	CodexRead                     *delegation.ReadLaunch
	// Only Run's bounded inherited-host decoder constructs this selection.
	shell *shellinfra.Config
}
type NativeRuntime struct {
	cancel                   context.CancelFunc
	browser                  *browserdesktop.Exchange
	conversations            *ChatIngress
	chatComputer             *relaydesktop.Adapter
	results                  *results.Native
	profile                  *QualifiedProfile
	store                    *accessrepo.Store
	journal                  *chatrepo.Repository
	chat                     *chatlifecycle.Service
	ingress                  *ComputerIngress
	connector                *computerConnector
	mutations                *SettingsMutationIngress
	settingsDelivery         *delivery.Delivery
	settingsStore            *settingsdesktop.Exchange
	mutationStore            *mutationrepo.Repository
	stageOwner               *stageinfra.Owner
	closed                   atomic.Bool
	closeOnce                sync.Once
	closeErr                 error
	retirement               *nativeRetirement
	fresh                    *fresh.Session
	freshCloseMu             sync.Mutex
	freshCloseAttempted      bool
	historicalProcessUnknown bool
	historyAuthority         *chathistory.Authority
	history                  *chathandoff.HistoryReader
	retiredArchive           *chatarchive.Service
	codexRead                *selection.Service
}

func NewNativeRuntime(ctx context.Context, launch NativeLaunch, generation string) (*NativeRuntime, error) {
	if launch.StartupMode != "" && launch.StartupMode != "normal" && launch.StartupMode != "fresh" {
		return nil, profileFailure(ProfileInvalid)
	}
	if launch.StartupMode == "fresh" && (launch.PreviousHostDrainConfirmed || launch.HostLifetimeID == "" || launch.ChildLaunchID == "") {
		return nil, profileFailure(ProfileInvalid)
	}
	if launch.CodexRead != nil && !launch.CodexRead.Valid() {
		return nil, profileFailure(ProfileInvalid)
	}
	if ctx == nil || ctx.Err() != nil || !desktop.ValidID(launch.OwnerID) || !desktop.ValidID(launch.ComputerID) || !desktop.ValidID(generation) || !validProfilePath(launch.Home) || (launch.StoreMode != "create" && launch.StoreMode != "open") {
		return nil, profileFailure(ProfileInvalid)
	}
	if (launch.HostLifetimeID != "" || launch.ChildLaunchID != "") && (!desktop.ValidID(launch.HostLifetimeID) || !desktop.ValidID(launch.ChildLaunchID)) {
		return nil, profileFailure(ProfileInvalid)
	}
	if launch.SettingsMutations && launch.HostLifetimeID == "" {
		return nil, profileFailure(ProfileInvalid)
	}
	if err := recoverynative.RefusePending(launch.Profile); err != nil {
		return nil, err
	}
	qualified, err := QualifyProfile(launch.Profile)
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(ctx)
	runtime := &NativeRuntime{profile: qualified, cancel: cancel}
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
		chat = runtime.fresh.Root()
	}
	journalRoot := chatrepo.Root{Path: chat.Path, ProfileID: chat.ProfileID, Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}
	limits := chatrepo.Limits{Bytes: 1048576, Records: 4096}
	if launch.StartupMode == "fresh" {
		runtime.journal, err = chatrepo.New(ctx, journalRoot, limits)
	} else if launch.HostLifetimeID != "" {
		runtime.retirement, err = newNativeRetirement(ctx, launch, generation, chat)
		if err != nil {
			return fail(err)
		}
		runtime.journal, err = runtime.retirement.openJournal(ctx, launch.StoreMode, journalRoot, limits)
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
		runtime.mutations, err = settingsMutationIngress(runtime.ingress, computerport.RelayMutations{Repository: runtime.mutationStore, Native: fileOwners, Digester: filesystem.Digester{}})
		if err != nil {
			return fail(err)
		}
		_, _ = runtime.mutations.selftest.Configure(context.Background(), selftestsvc.ConfigureCommand{Baseline: stageBaseline, Owner: runtime.stageOwner, Lifetime: lifetime})
		runtime.settingsStore, err = settingsdesktop.NewExchange(lifetime, peer)
		if err != nil {
			return fail(err)
		}
		runtime.settingsDelivery, err = newSettingsDelivery(runtime.mutations, runtime.settingsStore)
		if err != nil {
			return fail(err)
		}
		if _, _, err := qualified.Roots(); err != nil {
			return fail(err)
		}
		// External MCP and Settings share the same mutation journal, native owner,
		// retained attempt map and retirement fence. No second executor is opened.
		runtime.connector.mutations = runtime.mutations
		if launch.shell != nil {
			// Unsupported or changed native support withholds only Shell. The
			// established file Computer keeps its own independently valid route.
			factory, shellErr := shellinfra.New(lifetime, *launch.shell, accessrepo.Clock{}, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode), desktop.ValidID)
			if shellErr == nil {
				runtime.connector.processes = factory.Select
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
		runtime.connector.codexRead = &connectorCodexRead{hostID: launch.CodexRead.HostID, reader: selectedthread.ReaderFunc(runtime.ReadSelectedCodex)}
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
func (r *NativeRuntime) Close() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		r.closed.Store(true)
		r.closeErr = r.closeResources()
	})
	return r.closeErr
}

func (r *NativeRuntime) closeResources() error {
	r.historyAuthority.Close()
	if r.cancel != nil {
		r.cancel()
	}
	var failures []error
	// Close admission under the ledger lock before joining native and terminal work.
	if r.mutations != nil {
		_, _ = r.mutations.selftest.CloseStageAdmission(context.Background(), selftestsvc.CloseStageAdmissionCommand{})
		_, _ = r.mutations.selftest.StopParent(context.Background(), selftestsvc.StopParentCommand{})
	}
	if r.stageOwner != nil {
		failures = append(failures, r.stageOwner.Close())
	}
	if r.mutations != nil {
		_, _ = r.mutations.selftest.WaitStage(context.Background(), selftestsvc.WaitStageCommand{})
		_, _ = r.mutations.selftest.WaitParent(context.Background(), selftestsvc.WaitParentCommand{})
		_, err := r.mutations.selftest.CloseCustody(context.Background(), selftestsvc.CloseCustodyCommand{})
		failures = append(failures, err)
	}
	failures = append(failures, r.closeCodexRead())
	if r.ingress != nil {
		_, err := r.ingress.root.Withdraw(context.Background(), publication.WithdrawCommand{})
		failures = append(failures, err)
	}
	if r.connector != nil {
		failures = append(failures, r.connector.Shutdown())
	}
	if r.mutations != nil {
		_, _ = r.mutations.selftest.JoinCollectors(context.Background(), selftestsvc.JoinCollectorsCommand{})
	}
	if r.chat != nil {
		failures = append(failures, r.chat.FreezeAdmissions(context.Background()))
	}
	if r.results != nil {
		failures = append(failures, r.results.Close())
	}
	if r.journal != nil {
		failures = append(failures, r.journal.Close())
	}
	if r.store != nil {
		failures = append(failures, r.store.Close())
	}
	if r.mutationStore != nil {
		failures = append(failures, r.mutationStore.Close())
	}
	if r.retirement != nil {
		failures = append(failures, r.retirement.repo.Close())
	}
	if r.fresh != nil {
		failures = append(failures, r.fresh.Close())
	}
	if r.profile != nil {
		failures = append(failures, r.profile.Close())
	}
	return errors.Join(failures...)
}

func (r *NativeRuntime) Methods() (map[string]desktop.Method, error) {
	if r == nil || r.closed.Load() || r.ingress == nil || r.browser == nil || r.conversations == nil || r.chatComputer == nil {
		return nil, errors.New("native_runtime_unavailable")
	}
	// Every set is conflict-checked against every other, history and the retired
	// archive included. The owner engine is reachable only through Go delivery
	// policy: there is no second public edit/ACK path around durable pending
	// publication.
	merged, err := desktop.Merge(
		desktop.When(r.history != nil, func() map[string]desktop.Method { return conversation.Methods(conversationct.NewHistory(r.history)) }),
		desktop.When(r.retiredArchive != nil, func() map[string]desktop.Method { return archivedesktop.Methods(r.retiredArchive) }),
		r.ingress.Methods(), r.connector.Methods(), r.browser.Methods(), r.conversations.Methods(), r.chatComputer.Methods(),
		desktop.When(r.retirement != nil, r.retirementMethods),
		desktop.When(r.fresh != nil, r.freshSessionMethods),
		desktop.When(r.settingsDelivery != nil, func() map[string]desktop.Method { return settingsdesktop.Delivery{Owner: r.settingsDelivery}.Methods() }),
		desktop.When(r.settingsDelivery != nil, func() map[string]desktop.Method { return r.settingsStore.Methods() }),
	)
	if err != nil {
		return nil, errors.New("native_method_conflict")
	}
	if r.fresh == nil {
		return merged, nil
	}
	admitted := func() bool { return !r.closed.Load() && r.fresh.Verify() == nil }
	return desktop.Guard(merged, admitted, sessiondesktop.Unconfirmed), nil
}
