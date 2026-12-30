package container

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	sessionrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/session"
	fencepeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/fence"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	fencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	fencect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	memberrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/lifecycle"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	handoffrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/handoff"
	selectionrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/selection"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/socket"
)

// computerAuthority is the launch root under a state directory that the
// connector, its processes and the context owner share. The desktop app names
// it the same.
func computerAuthority(directory string) string {
	return filepath.Join(directory, "secure-mcp-connector", "computer-authority")
}

// launchOwners are the owners of one launch root: the one fence, which the
// context owner raises and every member's call is admitted by, and the one
// lifetime.
type launchOwners struct {
	fence    *fencesvc.Service
	lifetime *lifecyclesvc.Service
}

func newExecutionFence(directory string) (*fencesvc.Service, error) {
	files, err := fencerepo.New(computerAuthority(directory))
	if err != nil {
		return nil, err
	}
	return fencesvc.New(files, time.Now), nil
}

func newLaunchOwners(directory string) (launchOwners, error) {
	fence, err := newExecutionFence(directory)
	if err != nil {
		return launchOwners{}, err
	}
	markers, err := lifecyclerepo.New(computerAuthority(directory))
	if err != nil {
		return launchOwners{}, err
	}
	lifetime, err := lifecyclesvc.New(markers, fencesvc.Borrow(fence))
	if err != nil {
		return launchOwners{}, err
	}
	return launchOwners{fence, lifetime}, nil
}

func (r *owners) openLaunchRoot(directory string) (err error) {
	r.launch, err = newLaunchOwners(directory)
	return err
}

// fences is the launch root's fence as the context owner raises it. A launch
// without a state directory builds no context owner and never asks.
func (l launchOwners) fences(string) (client.ContextFences, error) {
	return fencepeer.New(fencect.New(l.fence)), nil
}

// members admits the connections of the connector to the launch root. A launch
// without a state directory has the owners of no root, which admit none.
func (l launchOwners) members() socket.Sessions {
	return memberrpc.Sessions(func() *lifecyclesvc.Connection {
		return lifecyclesvc.Connect(l.lifetime, lifecyclesvc.ConnectionDependencies{
			Gate: &sync.Mutex{}, Fence: fencesvc.Borrow(l.fence), Timers: systemclock.System{}})
	}, bind.Member)
}

// publishedMethods is the modules' closed list of what a connector's socket may serve.
func publishedMethods() (socket.Published, error) {
	return socket.Publish(connectorrpc.Published(), auditrpc.Published(), selectionrpc.Published(), handoffrpc.Published())
}

// DialConnector starts connector endpoints whose every connection is a member.
func DialConnector(members socket.Sessions) (func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error), error) {
	published, err := publishedMethods()
	if err != nil {
		return nil, err
	}
	return connectorinfra.Transports(connectorrpc.Listen(published, members)), nil
}

// LaunchRoot is the launch root of one state directory as a composition that
// serves a connector's member itself takes it: the root's owner, which prepares
// a launch for the member, the sessions that admit members to it and what the
// desktop asks of it.
func LaunchRoot(directory string) (lifecyclesvc.Launch, socket.Sessions, map[string]envelope.Method, error) {
	launch, err := newLaunchOwners(directory)
	if err != nil {
		return lifecyclesvc.Launch{}, nil, nil, err
	}
	asked, err := invocation.Open(bind.Launch(launch.lifetime, launch.fence))
	return lifecyclesvc.Launch{Owner: launch.lifetime}, launch.members(), asked, err
}

// ContextFences is the execution fence of one state directory as the context
// owner raises it, for a composition that serves the context owner alone.
func ContextFences(directory string) (client.ContextFences, error) {
	fence, err := newExecutionFence(directory)
	if err != nil {
		return nil, err
	}
	return fencepeer.New(fencect.New(fence)), nil
}

// storageArea is what one start keeps on disk: the profile roots and the owners
// over them.
type storageArea struct {
	buildID, generation string
	launch              launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]
	owned               *owners
	// computer and chat are the profile roots the start verified; a fresh
	// session replaces chat.
	computer, chat profile.Root
	stageOwners    assembly.Lazy[*stageinfra.Owner]
}

func (a *storageArea) peer() wire.Context {
	return wire.Context{ProfileId: a.launch.Profile.ProfileID, BackendGeneration: a.generation}
}

// binding is who the Access Store belongs to.
func (a *storageArea) binding() accessrepo.Binding {
	return accessrepo.Binding{ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID, ComputerID: a.launch.ComputerID}
}

// typed are the methods of the typed contracts, as far as this launch has their
// services.
func (r *nativeRuntime) typed() (map[string]envelope.Method, error) {
	claim, state := r.settingsClaim, settingsrpc.New(r.settings).Shown
	return invocation.Open(
		bind.Chat(bind.ChatServices{
			Archive: r.retiredArchive, History: r.history, Operations: r.operations, Saved: r.savedChat,
			Sender: r.conversations.Sender, Tasks: r.prepared, Retirement: r.retirement,
			Turns: r.conversations.Service, Reads: r.reads, Browser: r.browser,
		}),
		bind.Session(r.fresh != nil, r.session),
		bind.Route(r.codexRoute, claim),
		bind.Model(r.modelRollback, claim),
		bind.Registry(r.liveTasks),
		bind.HandoffOwner(r.handoff.Owner()),
		bind.Launch(r.launch.lifetime, r.launch.fence),
		bind.Browse(SettingsReads(r.ingress.held, r.ingress.root)),
		bind.Host(r.desktopFacts),
		bind.Settings(r.settings, claim),
		// A launch without a settings document has no owner of the key either.
		bind.Custody(r.custody, state, claim),
		bind.Folders(r.folders, state, r.folderAdmissions, claim),
		bind.Authority(r.reserving.Authority, state, claim),
		bind.Connection(r.connection, state, claim),
		bind.Connector(r.connector.Service),
		bind.SelfTest(r.connector.Service != nil, SelfTestSelection(func() func(context.Context) (*selftestsvc.Slot, error) {
			return r.ingress.selfTest(r.connector)
		})),
		bind.Support(evidencerpc.Where(r.settings != nil && r.support != nil, r.support), claim),
	)
}

// Methods is the runtime's whole method set, offered only while it is open and
// holds every owner the set needs.
func (r *nativeRuntime) Methods() (map[string]envelope.Method, error) {
	return launchcommand.Offer(r, (*nativeRuntime).ready, (*nativeRuntime).methods)
}

func (r *nativeRuntime) ready() bool {
	return launchcommand.Ready(r.lifetime.Closed(), r.ingress != nil, r.browser != nil, r.conversations != nil)
}

func (r *nativeRuntime) methods() (map[string]envelope.Method, error) {
	typed, err := r.typed()
	if err != nil {
		return nil, err
	}
	// Every set is conflict-checked against every other. The owner engine is reachable
	// only through Go delivery policy: no second public edit/ACK path avoids it.
	merged, err := envelope.Merge(typed,
		r.ingress.Methods(),
		r.connector.Methods())
	if err != nil {
		return nil, errors.New("native_method_conflict")
	}
	admitted := sessionrpc.Admitted(r.session, r.lifetime.Closed)
	return envelope.GuardWhen(r.fresh != nil, merged, admitted, sessionrpc.Unconfirmed), nil
}

// closeCodexRead shuts the read before the handoff ends the lifetime they share,
// ends the handoff, which joins its calls, and then ends the read, which lets go
// of the scratch. Each is asked whatever the one before it said, and what every
// one of them left is told.
func (r *nativeRuntime) closeCodexRead() error {
	_, shut := r.codexRead.Shut(context.Background(), selection.ShutCommand{})
	retired := r.handoff.Retire(context.Background())
	_, err := r.codexRead.Close(context.Background(), selection.CloseCommand{})
	return errors.Join(shut, retired, err)
}
