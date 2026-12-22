package boot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"

	"github.com/legrch/farol/boot/container"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	chatarchive "github.com/legrch/farol/modules/chat/app/services/archive"
	chathandoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chathistory "github.com/legrch/farol/modules/chat/app/services/history"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	chatsession "github.com/legrch/farol/modules/chat/app/services/session"
	inspectioncommand "github.com/legrch/farol/modules/chat/command/inspection"
	recoverycommand "github.com/legrch/farol/modules/chat/command/recovery"
	conversationct "github.com/legrch/farol/modules/chat/contracts/conversation"
	archivedesktop "github.com/legrch/farol/modules/chat/desktop/archive"
	browserdesktop "github.com/legrch/farol/modules/chat/desktop/browser"
	"github.com/legrch/farol/modules/chat/desktop/conversation"
	sessiondesktop "github.com/legrch/farol/modules/chat/desktop/session"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/infra/native/fresh"
	recoverynative "github.com/legrch/farol/modules/chat/infra/native/recovery"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/modules/chat/infra/result"
	computerclient "github.com/legrch/farol/modules/computer/app/ports/client"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	"github.com/legrch/farol/modules/computer/app/services/publication"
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
	installcommand "github.com/legrch/farol/modules/release/command/install"
	"github.com/legrch/farol/modules/release/command/launcher"
	slotcommand "github.com/legrch/farol/modules/release/command/slot"
	updatercommand "github.com/legrch/farol/modules/release/command/updater"
	slotnative "github.com/legrch/farol/modules/release/infra/native/slot"
	"github.com/legrch/farol/modules/task/app/services/selection"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/cli"
	"github.com/legrch/farol/transport/desktop"
)

// BuildID is set by the build via -ldflags; it cannot be overridden by a client.
var BuildID = "development"

// usage answers every argument no command owns.
const usage = "usage: farol serve --profile <id>"

func Serve(ctx context.Context, profileID string, in io.ReadCloser, out io.WriteCloser) error {
	return serve(ctx, profileID, nil, in, out)
}

func serve(ctx context.Context, profileID string, launch *launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], in io.ReadCloser, out io.WriteCloser) error {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return err
	}
	generation := hex.EncodeToString(bytes[:])
	tasks, err := taskMethods()
	if err != nil {
		return err
	}
	return launchcommand.Host(ctx, launch, generation, NewNativeRuntime, func(native map[string]desktop.Method) error {
		methods, err := desktop.Merge(tasks, native)
		if err != nil {
			return errors.New("native_method_conflict")
		}
		server, err := desktop.New(desktop.Config{BuildID: BuildID, ProfileID: profileID, Generation: generation, Methods: methods})
		if err != nil {
			return err
		}
		return server.Serve(ctx, in, out)
	})
}

// commandTable registers every command, serve included, by its exact first
// argument. A one-shot command is named by its module and built by its root in
// boot/container when it runs, so registering builds no graph. An entry with
// another stream signature is a plain forwarding function that passes the same
// values on; no stream is wrapped.
func commandTable() (cli.Table, error) {
	slot := func() slotcommand.Dependencies[*slotnative.Publisher] { return container.ReleaseSlot(BuildID) }
	recovery := func() recoverycommand.Dependencies { return container.ChatRecovery(BuildID) }
	preservation := func() recoverycommand.Dependencies { return container.ChatPreservation(BuildID) }
	inspection := func() inspectioncommand.Dependencies { return container.ChatInspection(BuildID) }
	return cli.NewTable(
		cli.Defer(launcher.New, container.ReleaseLauncher),
		cli.Defer(updatercommand.NewClosed, container.ReleaseClosedHelper),
		cli.Defer(updatercommand.NewLive, container.ReleaseLiveHelper),
		cli.Defer(recoverycommand.NewDiscover, preservation),
		cli.Defer(recoverycommand.NewObserve, preservation),
		cli.Defer(recoverycommand.NewPreserve, preservation),
		cli.Defer(slotcommand.New, slot),
		cli.Defer(recoverycommand.NewPrepare, recovery),
		cli.Defer(recoverycommand.NewInspect, recovery),
		cli.Defer(recoverycommand.NewInspectPrepared, recovery),
		cli.Defer(recoverycommand.NewPrepareInstalled, recovery),
		cli.Defer(inspectioncommand.NewState, inspection),
		cli.Defer(inspectioncommand.NewTerminated, inspection),
		cli.Defer(inspectioncommand.NewTerminal, inspection),
		cli.Defer(installcommand.New, container.ReleaseInstall),
		launchcommand.New(launchcommand.Dependencies[delegation.LaunchFlag, *delegation.LaunchFlag, *delegation.ReadLaunch, *shellinfra.Config]{DecodeRead: delegation.DecodeReadLaunch, DecodeShell: decodeShellLaunch, ShellLimit: shellinfra.LaunchMaximumBytes, Serve: serve}),
	)
}

// Run dispatches the exact first argument to its command; diagnostics never use
// stdout. Anything else, and a table that cannot be built, answers with the
// usage line and writes nothing to stdout.
func Run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	commands, err := commandTable()
	if err != nil {
		commands = cli.Table{}
	}
	return commands.Run(args, in, out, diagnostics, usage)
}

// decodeShellLaunch decodes the inherited Shell metadata against what the host
// already fixed about this child.
func decodeShellLaunch(raw []byte, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]) (*shellinfra.Config, error) {
	return shellinfra.DecodeLaunch(raw, shellinfra.Launch{BuildID: BuildID, ProfileID: launch.Profile.ProfileID, HostLifetimeID: launch.HostLifetimeID,
		ChildLaunchID: launch.ChildLaunchID, Home: launch.Home, SettingsMutations: launch.SettingsMutations}, desktop.ValidID)
}

type NativeRuntime struct {
	buildID                  string
	lifetime                 desktop.Lifetime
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

// NewNativeRuntime composes the native application of one checked launch under
// this build.
func NewNativeRuntime(ctx context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], generation string) (*NativeRuntime, error) {
	return composeNativeRuntime(ctx, launch, generation, BuildID)
}

// composeNativeRuntime composes over the launch's qualified profile. A failed
// composition closes everything it built.
func composeNativeRuntime(ctx context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], generation, buildID string) (*NativeRuntime, error) {
	if err := launch.Check(ctx, generation, desktop.ValidID); err != nil {
		return nil, err
	}
	if err := recoverynative.RefusePending(launch.Profile); err != nil {
		return nil, err
	}
	qualified, err := profile.Qualify(launch.Profile)
	if err != nil {
		return nil, err
	}
	runtime := &NativeRuntime{buildID: buildID, profile: qualified, lifetime: desktop.NewLifetime(ctx)}
	if err := runtime.compose(ctx, launch, generation); err != nil {
		return nil, errors.Join(err, runtime.Close())
	}
	return runtime, nil
}

// compose builds the owners in the order their custody requires. What a step
// built stays in the runtime, so a later failure closes it.
func (r *NativeRuntime) compose(ctx context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], generation string) error {
	lifetime := r.lifetime.Context()
	computer, chat, err := r.profile.Roots()
	if err != nil {
		return err
	}
	r.store, err = accessrepo.OpenMode(launch.StoreMode, computer.Path, accessrepo.Binding{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID}, accessrepo.Clock{})
	if err != nil {
		return err
	}
	r.fresh, chat, err = fresh.Start(ctx, launch.StartupMode, chat, generation)
	if err != nil {
		return err
	}
	r.composeSession()
	err = r.composeJournal(ctx, launch, generation, chat)
	if err != nil {
		return err
	}
	if _, _, err := r.profile.Roots(); err != nil {
		return err
	}
	scope := journal.Scope{ProfileID: launch.Profile.ProfileID, BackendGeneration: generation}
	peer := wire.Context{ProfileId: launch.Profile.ProfileID, BackendGeneration: generation}
	err = r.composeChat(ctx, lifetime, launch, chat, scope, peer, r.fresh.StoreMode(launch.StoreMode))
	if err != nil {
		return err
	}
	files, err := r.composeComputer(lifetime, launch, computer, peer)
	if err != nil {
		return err
	}
	err = launch.Settings(func() error { return r.composeSettings(ctx, lifetime, launch, computer, peer, files) })
	if err != nil {
		return err
	}
	err = r.composeHistory(lifetime, launch, scope, chat)
	if err != nil {
		return err
	}
	r.composeCodexRead(lifetime, launch.CodexRead)
	return r.fresh.Reverify()
}

// composeComputer builds the root's file owners, ingress, connector, the Stop
// and connection check owners and the one Chat/Computer join.
func (r *NativeRuntime) composeComputer(lifetime context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], computer profile.Root, peer wire.Context) (*filesystem.Policies, error) {
	files, err := filesystem.NewPolicies(launch.Home, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode))
	if err != nil {
		return nil, err
	}
	r.ingress, err = newComputerIngress(r.store, r.chat, files, peer, launch.OwnerID, launch.ComputerID)
	if err != nil {
		return nil, err
	}
	journal, err := accessrepo.NewConnectorJournal(r.store)
	if err != nil {
		return nil, err
	}
	r.connector, err = newComputerConnector(lifetime, r.ingress, r.buildID, journal, accessrepo.Clock{}, func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (computerclient.ConnectorTransport, error) {
		listener, err := desktop.StartConnector(ctx, binding, methods)
		return connectordesktop.NewListener(listener), err
	}, r.store, r.store)
	if err != nil {
		return nil, err
	}
	// Root-selected Go owner and native boot reader. No renderer can construct
	// a Stop admission; an unqualified empty host lifetime fails closed.
	r.ingress.stopOwner = connectorsvc.NewOriginalStopOwner(
		r.store, nativeboot.New(), r.connector,
		connectorsvc.StopScope{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID,
			ComputerID: launch.ComputerID, BackendGeneration: peer.BackendGeneration,
			HostLifetimeID: launch.HostLifetimeID},
	)
	// One Go owner for the explicitly clicked connection check. It shares
	// the existing Access Store lifetime lock and native connector instance;
	// no startup/browser Send is performed by composition.
	r.ingress.checkOwner = connectorsvc.NewConnectionCheckOwner(
		r.store, r.connector, connectorsvc.ConnectionCheckScope{
			ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID,
			ComputerID: launch.ComputerID,
		},
	)
	r.chatComputer, err = NewChatComputerIngress(r.conversations, r.ingress)
	return files, err
}

// Close releases only this lifetime's descriptors once. It neither unlinks a
// journal claim nor qualifies clean retirement. EOF/exit alone cannot authorize
// reopen, admission restoration, a new root or recovery of an unknown publication.
// Previous-session successors retain their receipt/ACK/terminal requirements.
// Fresh admission qualifies new owners separately and never reopens this session.
// The order spans Task, Computer and Chat, so it stays with the runtime.
func (r *NativeRuntime) Close() error { return desktop.Owned(r, (*NativeRuntime).release)() }

func (r *NativeRuntime) release() error {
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
		desktop.Owned(r.results, (*result.Native).Close),
		desktop.Owned(r.journal, (*chatrepo.Repository).Close),
		desktop.Owned(r.store, (*accessrepo.Store).Close),
		desktop.Owned(r.mutationStore, (*mutationrepo.Repository).Close),
		desktop.Owned(r.handoffRepo, (*handoffrepo.Repository).Close),
		desktop.Owned(r.fresh, (*fresh.Session).Close),
		desktop.Owned(r.profile, (*profile.Qualified).Close),
	)
}

// freezeForRetirement joins and freezes every owner of this runtime, in the one
// order retirement and a fresh-session close share, and returns Chat's clean
// retirement. The order spans Task, Computer and Chat, so it stays with the
// runtime lifetime. The first failed step ends it.
func (r *NativeRuntime) freezeForRetirement(ctx context.Context) (repo.CleanRetirement, error) {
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
	retired, err := r.chat.Retire(ctx, chatlifecycle.RetireCommand{})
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
	return retired.Retirement, nil
}

// Methods is the runtime's whole method set, offered only while it is open and
// holds every owner the set needs.
func (r *NativeRuntime) Methods() (map[string]desktop.Method, error) {
	return launchcommand.Offer(r, (*NativeRuntime).ready, (*NativeRuntime).methods)
}

func (r *NativeRuntime) ready() bool {
	return !r.lifetime.Closed() && r.ingress != nil && r.browser != nil && r.conversations != nil && r.chatComputer != nil
}

func (r *NativeRuntime) methods() (map[string]desktop.Method, error) {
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
