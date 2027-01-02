package container

import (
	"context"
	"sync"
	"time"

	chatport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/session"
	fencepeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	computerlaunch "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	fenceapi "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	lifecyclerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	fencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/fence"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/socket"
)

// Both memberships share the execution fence raised by the context owner.
// The desktop prepares and stops only the primary lifetime.
type launchOwners struct {
	fence    *fence.Capability
	lifetime *lifecyclecap.Capability
	// root is the lifetime as the members ask it; a launch without a state
	// directory has none.
	root, local capability.LaunchRoot
}

func newExecutionFence(directory string) (*fence.Capability, error) {
	files, err := fencerepo.New(lifecyclerepo.Root(directory))
	if err != nil {
		return nil, err
	}
	return fence.New(files, time.Now), nil
}

func newLaunchOwners(directory string) (launchOwners, error) {
	gate, err := newExecutionFence(directory)
	if err != nil {
		return launchOwners{}, err
	}
	primary, local, err := ConnectorLifetimes(directory, gate)
	if err != nil {
		return launchOwners{}, err
	}
	return launchOwners{fence: gate, lifetime: primary, root: primary, local: local}, nil
}

// ConnectorLifetimes binds independent marker stores under one execution fence.
func ConnectorLifetimes(directory string, gate *fence.Capability) (*lifecyclecap.Capability, *lifecyclecap.Capability, error) {
	primary, err := connectorLifetime(lifecyclerepo.Root(directory), gate)
	if err != nil {
		return nil, nil, err
	}
	local, err := connectorLifetime(lifecyclerepo.LocalRoot(directory), gate)
	if err != nil {
		return nil, nil, err
	}
	return primary, local, nil
}

func connectorLifetime(root string, gate *fence.Capability) (*lifecyclecap.Capability, error) {
	markers, err := lifecyclerepo.New(root)
	if err != nil {
		return nil, err
	}
	return lifecyclecap.New(markers, gate)
}

func (r *container) openLaunchRoot(directory string) (err error) {
	r.launch, err = newLaunchOwners(directory)
	return err
}

// fences is the launch root's fence as the context owner raises it. A launch
// without a state directory builds no context owner and never asks.
func (l launchOwners) fences(string) (chatport.ContextFences, error) {
	return fencepeer.New(fenceapi.New(l.fence)), nil
}

// ConnectorMembers admits connections to one slot under the shared fence. A launch
// without a state directory has the owners of no root, which admit none.
func ConnectorMembers(root capability.LaunchRoot, gate *fence.Capability) socket.Sessions {
	return lifecyclerpc.Sessions(func() *lifecycle.Service {
		return lifecycle.New(lifecycle.Deps{
			Gate: &sync.Mutex{}, Root: root, Fence: gate, Timers: systemclock.System{}})
	}, MemberCalls)
}

// publishedMethods is the modules' closed list of what a connector's socket may serve.
func publishedMethods() (socket.Published, error) {
	return socket.Publish(connector.Published(), audit.Published(), handoff.Published())
}

// DialConnector starts connector endpoints whose every connection is a member.
func DialConnector(members socket.Sessions) (func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclientport.ConnectorTransport, error), error) {
	published, err := publishedMethods()
	if err != nil {
		return nil, err
	}
	return connectorclient.Transports(connector.Listen(published, members)), nil
}

// storageArea is what one start keeps on disk: the profile roots and the owners
// over them.
type storageArea struct {
	buildID, generation string
	launch              computerlaunch.Launch[*tasklaunch.Read, *shell.Config]
	owned               *container
	// computer and chat are the profile roots the start verified; a fresh
	// session replaces chat.
	computer, chat profile.Root
}

func (a *storageArea) peer() wire.Context {
	return wire.Context{ProfileId: a.launch.Profile.ProfileID, BackendGeneration: a.generation}
}

// binding is who the Access Store belongs to.
func (a *storageArea) binding() access.Binding {
	return access.Binding{ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID, ComputerID: a.launch.ComputerID}
}

// typed are the methods of the typed contracts, as far as this launch has their
// services.
func (r *container) typed() (map[string]envelope.Method, error) {
	claim, state := r.computer().settingsClaim, settings.New(r.computer().settings).Shown
	return invocation.Open(
		ArchiveCalls(r.chat().retiredArchive),
		HistoryCalls(r.chat().history),
		OperationCalls(r.chat().operations),
		ConversationCalls(r.chat().savedChat),
		TaskCalls(r.chat().prepared),
		RetirementCalls(r.chat().retirement),
		TurnCalls(r.chat().conversations.Service),
		ReadCalls(r.chat().reads),
		BrowserCalls(r.chat().browser),
		SessionCalls(r.fresh != nil, r.chat().session),
		ModelCalls(r.task().modelRollback, claim),
		RegistryCalls(r.chat().tabs),
		HandoffOwnerCalls(r.task().owner),
		OwnedCommandCalls(r.computer().chatGPT),
		LaunchCalls(r.launch.lifetime, r.launch.fence),
		BrowseCalls(SettingsReads(r.computer().ingress.root, r.computer().ingress.browsing)),
		HostCalls(r.computer().desktopFacts),
		SettingsCalls(r.computer().settings, claim),
		// A launch without a settings document has no owner of the key either.
		CustodyCalls(r.computer().custody, state, claim),
		FoldersCalls(r.computer().approved, r.computer().folders, state, r.computer().folderGuide, claim),
		AuthorityCalls(r.computer().authority, r.computer().holds, state, claim),
		ConnectionCalls(r.computer().connection, state, claim),
		ConnectorCalls(r.computer().chatGPT.Service),
		SupportCalls(evidence.Where(r.computer().settings, r.computer().support), claim),
	)
}

// Methods is the runtime's whole method set, offered only while it is open and
// holds every owner the set needs.
func (r *container) Methods() (map[string]envelope.Method, error) {
	return computerlaunch.Offer(r, (*container).ready, (*container).methods)
}

func (r *container) ready() bool {
	return computerlaunch.Ready(r.lifetime.Closed(), r.computer().ingress != nil, r.chat().browser != nil, r.chat().conversations != nil)
}

func (r *container) methods() (map[string]envelope.Method, error) {
	typed, err := r.typed()
	if err != nil {
		return nil, err
	}
	// Every set is conflict-checked against every other. The owner engine is reachable
	// only through Go delivery policy: no second public edit/ACK path avoids it.
	merged, err := computerlaunch.Merge(envelope.Merge, typed,
		r.computer().ingress.Methods(),
		r.computer().shared.Methods())
	if err != nil {
		return nil, err
	}
	admitted := session.Admitted(r.chat().session, r.lifetime.Closed)
	return envelope.GuardWhen(r.fresh != nil, merged, admitted, session.Unconfirmed), nil
}
