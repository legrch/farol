package container

import (
	"context"
	"runtime"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerpublicationpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/publication"
	computersettingspeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/settings"
	accesscap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	agentcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/agent"
	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	discovercap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/discover"
	effectcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/effect"
	handoffcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/handoff"
	lifetimecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/lifetime"
	observationcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/observation"
	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	publicationcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	policysvc "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	settingssvc "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	sourcesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	launchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	tasksettingspeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/codex"
	handoffrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/handoff"
	modelrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/model"
	policyrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/policy"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	daemonclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/daemon"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	gitclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/git"
	launchclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/launch"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	probeclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
	signatureclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/signature"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	taskpublicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	childrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/child"
	scratchrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/scratch"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/pkg/invocation"
)

// taskClient wires the two closed vocabularies. An unmapped slot has no service.
func taskClient(connectorClient identity.Client) task.Client {
	return map[identity.Client]task.Client{
		identity.ChatGPT:     task.ChatGPT,
		identity.ClaudeLocal: task.ClaudeLocal,
	}[connectorClient]
}

// taskOwners are the owners of Task.
type taskOwners struct {
	handoff       *handoffcap.Capability
	owner         *ownersvc.Service
	modelRollback *modelsvc.Service
}

// task is Task's owners.
func (r *container) task() *taskOwners {
	return &r.tasks
}

// ServeMethods is the part of the serve registry that needs no native runtime, so
// a launch-less serve has it too: Task's model policy, model catalogue and search
// for Codex, and the desktop's calls of tunnel.
func ServeMethods(conduit *tunnelcap.Capability, desktop *tunnelsvc.Service) (map[string]envelope.Method, error) {
	decoder := policyclient.JSONDecoder{}
	return invocation.Open(CodexCalls(codexDiscovery(nil)), TunnelCalls(desktop, conduit), PolicyCalls(policysvc.New(complete(policysvc.Deps{
		Policy:    modelPolicy(),
		Catalogue: decoder,
	}))))
}

// modelPolicy is a new policy of the models that Farol may ask Codex for. Each
// caller keeps its own for as long as it lives.
func modelPolicy() *policycap.Capability {
	return policycap.New(complete(policycap.Deps{
		Decoder:   policyclient.JSONDecoder{},
		Digester:  policyclient.SHA256Digester{},
		Supported: policy.Supported(),
	}))
}

// codexDiscovery looks for Codex in this account's places. pick runs a found one
// where the caller resolves it, and is nil where it only searches.
func codexDiscovery(pick clientport.CodexPick) *discovercap.Capability {
	return discovercap.New(discovercap.Deps{
		Places:     filesystemclient.Places(runtime.GOARCH),
		Files:      filesystemclient.Client{},
		Signatures: signatureclient.New(),
		Probe:      pick,
		Deadlines:  systemclock.System{},
	})
}

// taskReaders answers in process what the settings writer asks of Task.
func taskReaders() computersettingspeer.Client {
	rule := modelPolicy()
	current := tasksettingspeer.New(settingssvc.New(settingsclient.JSONDecoder{}, rule, settingsclient.JSONComparator{}))
	return computersettingspeer.New(current)
}

// taskCodex is the one Codex of a run: the check behind its grants, the clients
// those grants cover and the clock of both.
type taskCodex struct {
	verifier func() selectionclient.SelectionVerifier
	native   *codexclient.Native
	now      func() time.Time
}

func newTask(span context.Context, owned *container) *taskArea {
	return &taskArea{
		lifetime: span,
		owned:    owned,
		rights:   task.SelectedRights(),
	}
}

// taskArea wires the handoff of this backend.
type taskArea struct {
	lifetime context.Context
	owned    *container
	// home is the account's and directory the state directory: the agents' side of
	// the handoff works in them.
	home      string
	directory string
	// read is the launch's selection; only a launch that made one asks for it.
	read launchcli.Read
	// rights are what the handoff of that launch serves.
	rights task.HandoffRights

	codex  assembly.Once[taskCodex]
	shared assembly.Once[capabilityport.Lifetime]
}

// compose wires the handoff of a launch over its one lifetime.
func (a *taskArea) compose(r *container, read launchcli.Read) {
	a.read = read
	r.task().handoff, r.computer().ingress.handoff, r.task().owner = a.handoff(computerpublicationpeer.Measured(r.computer().settings.Measured))
	// Only a launch that may start tasks publishes the proofs that offer it.
	// Without that the owner may still have to stop a task an earlier one made.
	r.computer().settings.Measure(a.rights.Starts(), childrepo.Owed(a.owned.profile, taskrepo.Unfinished))
}

func (a *taskArea) codexOf() taskCodex {
	return a.codex.Get(func() taskCodex {
		native := codexclient.NewNative()
		return taskCodex{native.Verifier, native, time.Now}
	})
}

// sharedLifetime is the run's one Task lifetime and its scratch.
func (a *taskArea) sharedLifetime() capabilityport.Lifetime {
	return a.shared.Get(func() capabilityport.Lifetime {
		qualified, chats, clients := a.owned.profile, a.owned.chat().conversations, a.codexOf().native.Clients
		opener := profileOpener{
			qualified: qualified,
			chat:      chats,
			clients:   clients,
		}
		return lifetimecap.New(scratchrepo.Selected{Resource: scratchrepo.New(a.read.TrustedTemp)}, opener, systemclock.System{}, time.Now)
	})
}

// TaskCurrentSource derives what a publication carries for Task from the saved
// facts of its request.
func TaskCurrentSource() *sourcepeer.Server {
	rule := modelPolicy()
	return sourcepeer.New(sourcesvc.New(settingsclient.JSONDecoder{}, rule))
}

// TaskCarrier derives what a publication of one profile carries for Task: the
// saved facts source answers for, joined with the approval published with them.
func TaskCarrier(profileID string, origin taskpublicationpeer.Resolver) computerpublicationpeer.Client {
	joined := publicationcap.New(taskpublicationpeer.Sources{Owner: origin}, profileID)
	return computerpublicationpeer.New(taskpublicationpeer.Carrier{Join: joined})
}

// handoff composes the task methods of the connector where the launch turned
// them on, and the owner's own methods of the host pipe with or without that.
// Nothing opens until the first call. measured is what the desktop proved last of
// its Codex, which the owner's stop asks in every launch.
func (a *taskArea) handoff(measured func() *sourcepeer.Controls) (*handoffcap.Capability, handoffsvc.Deps, *ownersvc.Service) {
	shared, current, chats := a.sharedLifetime(), a.owned.computer().ingress, a.owned.chat().conversations
	grants := taskPublication(current.published).Handoff(a.read.HostID, a.rights, shared.Scratch, a.codexOf().verifier, a.codexOf().now)
	deadlines := budgetcap.New(time.Now, systemclock.System{})
	published := taskpublicationpeer.Agents{
		Publication: taskPublication(current.published),
		Settings:    settingsclient.JSONDecoder{},
		Now:         time.Now,
	}
	work, codexHome := codexclient.WorkFolder(a.directory), codexclient.Home(a.home)
	daemon := daemonclient.NewDaemon(a.home, work, signatureclient.New())
	discovery := codexDiscovery(probeclient.New(work))
	// Both openings share one agent capability, which is inert until a read asks it.
	worker := agentcap.New(a.lifetime, complete(agentcap.Deps{
		Publication: published,
		Hosts:       discovery,
		Daemon:      daemon,
		Connections: daemonclient.NewConnections(work),
		Folders:     gitclient.Client{},
		Models:      modelPolicy(),
		ProfileID:   parentpeer.Origin(chats).ProfileID,
		HostID:      a.read.HostID,
		Home:        codexHome,
		Deadlines:   systemclock.System{},
	}))
	granting := &taskpublicationpeer.AgentGrants{
		Agents:   published,
		HostID:   a.read.HostID,
		Home:     codexHome,
		Scratch:  shared.Scratch,
		Verifier: a.codexOf().verifier,
		Now:      a.codexOf().now,
		Retained: grants.Retained,
	}
	run := handoffcap.New(complete(handoffcap.Deps{
		Rights:    a.rights,
		Clock:     systemclock.System{},
		Deadlines: systemclock.System{},
		Agents:    worker,
		Daemon:    daemon,
		Discovery: discovery,
		Lifetime:  shared,
		Open: handoffOpener{
			shared:    shared,
			chats:     chats,
			worker:    worker,
			granting:  granting,
			grants:    grants,
			deadlines: deadlines,
		},
	}))
	served := handoffsvc.Deps{
		Rights:    a.rights,
		Run:       run,
		Grants:    grants,
		Budget:    deadlines,
		Revisions: gitclient.Client{},
		Clock:     systemclock.System{},
		Deadlines: systemclock.System{},
	}
	// The owner's stop reaches the same server where this run remembers no way.
	owners := grants.Owners(measured)
	owners.Reach, owners.Home = func() (capabilityport.AgentReach, error) {
		return worker, nil
	}, codexHome
	return run, served, ownersvc.New(complete(ownersvc.Deps{
		Run:    run,
		Ways:   owners,
		Budget: deadlines,
		Clock:  systemclock.System{},
	}))
}

// CodexCalls is the search for the local Codex, which every launch has.
func CodexCalls(discovery codexrpc.Discovery) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { codexrpc.New(discovery).Register(server) },
		Procedures: []string{taskv1connect.CodexServiceDiscoverProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{codexrpc.Methods(opened)}
		},
	}
}

// PolicyCalls is the two reads of Task's model policy, which every launch has.
func PolicyCalls(holder policyrpc.Owner) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { policyrpc.New(holder).Register(server) },
		Procedures: []string{taskv1connect.PolicyServiceResolveProcedure, taskv1connect.PolicyServiceDescribeProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{policyrpc.Methods(opened)}
		},
	}
}

// ModelCalls opens the profile edit only for a launch that owns settings.
func ModelCalls(holder *modelsvc.Service, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { modelrpc.New(holder).Register(server) },
		Procedures: []string{taskv1connect.ModelServiceRollbackProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(holder != nil, func() map[string]envelope.Method { return modelrpc.Methods(opened, claim) })}
		},
	}
}

// HandoffCalls is the tasks that no Chat turn started, for one connector slot: what the
// owner granted decides which of the methods it has.
func HandoffCalls(tasks *handoffsvc.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { handoffrpc.New(tasks).Register(server) },
		Procedures: []string{
			taskv1connect.HandoffServiceCatalogueProcedure, taskv1connect.HandoffServiceListProcedure,
			taskv1connect.HandoffServiceStatusProcedure, taskv1connect.HandoffServiceResultProcedure,
			taskv1connect.HandoffServiceOperationProcedure, taskv1connect.HandoffServiceCreateProcedure,
			taskv1connect.HandoffServiceMessageProcedure, taskv1connect.HandoffServiceContinueProcedure,
			taskv1connect.HandoffServiceStopProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return handoffrpc.Methods(opened, handoffsvc.Rights(tasks))
		},
	}
}

// HandoffOwnerCalls is the same tasks for their owner, where this launch has a handoff.
func HandoffOwnerCalls(owned *ownersvc.Service) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { handoffrpc.NewOwner(owned).Register(server) },
		Procedures: []string{taskv1connect.OwnerServiceListProcedure, taskv1connect.OwnerServiceReleaseProcedure, taskv1connect.OwnerServiceStopProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(owned != nil, func() map[string]envelope.Method { return handoffrpc.OwnerMethods(opened) })}
		},
	}
}

type handoffOpener struct {
	shared    capabilityport.Lifetime
	chats     *ChatIngress
	worker    *agentcap.Capability
	granting  *taskpublicationpeer.AgentGrants
	grants    taskpublicationpeer.Grants
	deadlines *budgetcap.Capability
}

func (h handoffOpener) Open(launched func()) (none capabilityport.HandoffParts, err error) {
	p, err := h.shared.Open()
	if err != nil {
		return none, err
	}
	origin := parentpeer.Origin(h.chats)
	may, err := accesscap.New(complete(accesscap.Deps{
		Origin: origin,
		Work:   h.worker,
		Agents: h.granting,
		Clock:  systemclock.System{},
	}))
	if err != nil {
		return none, err
	}
	looks, err := observationcap.New(complete(observationcap.Deps{
		Origin:   origin,
		Journal:  p.Journal(),
		Lifetime: p,
		Access:   may,
		Grants:   h.grants,
		Clock:    systemclock.System{},
	}))
	if err != nil {
		return none, err
	}
	changes, err := effectcap.New(complete(effectcap.Deps{
		Origin:      origin,
		Journal:     p.Journal(),
		Lifetime:    p,
		Access:      may,
		Observation: looks,
		Projects:    h.worker,
		Revisions:   gitclient.Client{},
		IDs:         id.Random{},
		Clock:       systemclock.System{},
		Budget:      h.deadlines,
		Launches:    launchclient.New(launched),
	}))
	return capabilityport.HandoffParts{
		Origin:      origin,
		Journal:     p.Journal(),
		Lifetime:    p,
		Access:      may,
		Observation: looks,
		Projects:    h.worker,
		Effects:     changes,
	}, err
}
