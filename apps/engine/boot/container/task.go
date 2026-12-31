package container

import (
	"context"
	"runtime"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	modelpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/model"
	computerpublicationpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/publication"
	settingspeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/settings"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/agent"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/discover"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/effect"
	handoffcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/lifetime"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/observation"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/publication"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	policyapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
	settingsapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
	sourceapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/codex"
	handoffrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/handoff"
	modelrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/model"
	policyrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/policy"
	routerpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/route"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/signature"
	"github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	taskpublicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/infra/repos/child"
	"github.com/legrch/farol/apps/engine/modules/task/infra/repos/scratch"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// taskOwners are the owners of Task.
type taskOwners struct {
	handoff       *handoffcap.Capability
	owner         *owner.Service
	modelRollback *model.Service
	codexRoute    *route.Service
}

// task is Task's owners.
func (r *container) task() *taskOwners {
	return &r.tasks
}

// ServeMethods is the part of the serve registry that needs no native runtime, so
// a launch-less serve has it too: Task's model policy, model catalogue and search
// for Codex, and the desktop's calls of tunnel.
func ServeMethods(conduit *tunnelcap.Capability, desktop *tunnel.Service) (map[string]envelope.Method, error) {
	decoder := policyclient.JSONDecoder{}
	return invocation.Open(CodexCalls(codexDiscovery(nil)), TunnelCalls(desktop, conduit), PolicyCalls(policy.NewCatalogue(modelPolicy(), decoder)))
}

// modelPolicy is a new policy of the models that Farol may ask Codex for. Each
// caller keeps its own for as long as it lives.
func modelPolicy() *policy.Service {
	return policy.New(policyclient.JSONDecoder{}, policyclient.SHA256Digester{}, policy.Providers())
}

// codexDiscovery looks for Codex in this account's places. pick runs a found one
// where the caller resolves it, and is nil where it only searches.
func codexDiscovery(pick client.CodexPick) *discover.Capability {
	return discover.New(discover.Deps{Places: filesystem.Places(runtime.GOARCH), Files: filesystem.Client{},
		Signatures: signature.New(), Probe: pick, WithTimeout: context.WithTimeout})
}

// taskReaders answers in process what the settings writer asks of Task.
func taskReaders() (settingspeer.Client, modelpeer.Client) {
	rule := modelPolicy()
	current := settingsapi.New(settings.New(settingsclient.JSONDecoder{}, policy.Identities{Policy: rule}, settingsclient.JSONComparator{}))
	return settingspeer.New(current), modelpeer.New(policyapi.New(rule))
}

// taskCodex is the one Codex of a run: the check behind its grants, the clients
// those grants cover and the clock of both.
type taskCodex struct {
	verifier func() codexclient.SelectionVerifier
	native   *codexclient.Native
	now      func() time.Time
}

func newTask(span context.Context, owned *container) *taskArea {
	return &taskArea{lifetime: span, owned: owned, rights: task.SelectedRights()}
}

// taskArea wires the handoff of this backend.
type taskArea struct {
	lifetime context.Context
	owned    *container
	// home is the account's and directory the state directory: the agents' side of
	// the handoff works in them.
	home, directory string
	// read is the launch's selection; only a launch that made one asks for it.
	read launch.Read
	// rights are what the handoff of that launch serves.
	rights task.HandoffRights

	codex  assembly.Once[taskCodex]
	shared assembly.Once[capability.Lifetime]
}

// compose wires the handoff of a launch over its one lifetime.
func (a *taskArea) compose(r *container, read launch.Read) {
	a.read = read
	r.task().handoff, r.computer().ingress.handoff, r.task().owner = a.handoff(computerpublicationpeer.Measured(r.computer().settings.Measured))
	// Only a launch that may start tasks publishes the proofs that offer it.
	// Without that the owner may still have to stop a task an earlier one made.
	r.computer().settings.Measure(a.rights.Starts(), child.Owed(a.owned.profile, taskrepo.Unfinished))
}

func (a *taskArea) codexOf() taskCodex {
	return a.codex.Get(func() taskCodex {
		native := codexclient.NewNative()
		return taskCodex{native.Verifier, native, time.Now}
	})
}

// sharedLifetime is the run's one Task lifetime and its scratch.
func (a *taskArea) sharedLifetime() capability.Lifetime {
	return a.shared.Get(func() capability.Lifetime {
		qualified, chats, clients := a.owned.profile, a.owned.chat().conversations, a.codexOf().native.Clients
		return lifetime.New(scratch.Selected{Resource: scratch.New(a.read.TrustedTemp)}, func() (capability.Profile, error) {
			return OpenProfile(qualified, chats.Peer(), chats.Owner(), chats, clients)
		}, context.WithTimeout, time.Now)
	})
}

// TaskCurrentSource derives what a publication carries for Task from the saved
// facts of its request.
func TaskCurrentSource() *sourceapi.Server {
	rule := modelPolicy()
	return sourceapi.New(source.New(settingsclient.JSONDecoder{}, policy.Models{Policy: rule}))
}

// TaskCarrier derives what a publication of one profile carries for Task: the
// saved facts source answers for, joined with the approval published with them.
func TaskCarrier(profileID string, origin taskpublicationpeer.Resolver) computerpublicationpeer.Client {
	joined := publication.New(taskpublicationpeer.Sources{Owner: origin}, profileID)
	return computerpublicationpeer.New(taskpublicationpeer.Carrier{Join: joined})
}

// handoff composes the task methods of the connector where the launch turned
// them on, and the owner's own methods of the host pipe with or without that.
// Nothing opens until the first call. measured is what the desktop proved last of
// its Codex, which the owner's stop asks in every launch.
func (a *taskArea) handoff(measured func() *sourceapi.Controls) (*handoffcap.Capability, handoff.Deps, *owner.Service) {
	shared, current, chats := a.sharedLifetime(), a.owned.computer().ingress, a.owned.chat().conversations
	grants := taskPublication(current.published).Handoff(a.read.HostID, a.rights, shared.Scratch, a.codexOf().verifier, a.codexOf().now)
	deadlines := budget.New(time.Now, context.WithDeadline)
	published := taskpublicationpeer.Agents{Publication: taskPublication(current.published), Settings: settingsclient.JSONDecoder{}, Now: time.Now}
	work, codexHome := codexclient.WorkFolder(a.directory), codexclient.Home(a.home)
	daemon := codexclient.NewDaemon(a.home, work, signature.New())
	discovery := codexDiscovery(probe.New(work))
	// Both openings share one agent capability, which is inert until a read asks it.
	agents := sync.OnceValues(func() (*agent.Capability, error) {
		return agent.New(a.lifetime, agent.Deps{Publication: published,
			Hosts:  discovery,
			Daemon: daemon, Connections: codexclient.NewConnections(work), Folders: codexclient.Folders{},
			Models:    policy.AgentModels{Policy: modelPolicy()},
			ProfileID: parent.Origin(chats).ProfileID, HostID: a.read.HostID, Home: codexHome, WithTimeout: context.WithTimeout})
	})
	granting := &taskpublicationpeer.AgentGrants{Agents: published, HostID: a.read.HostID, Home: codexHome, Scratch: shared.Scratch,
		Verifier: a.codexOf().verifier, Now: a.codexOf().now, Retained: grants.Retained}
	run := handoffcap.New(handoffcap.Deps{Rights: a.rights, Clock: systemclock.System{}, WithDeadline: context.WithDeadline,
		WithTimeout: context.WithTimeout,
		Agents: func(ctx context.Context) error {
			worker, err := agents()
			if err != nil {
				// An agent capability that could not be made has nothing to end.
				return nil
			}
			return worker.Close(ctx)
		},
		Daemon: daemon.Close, Discovery: discovery.Close, Lifetime: shared.Retire,
		Open: func(launched func()) (none capability.HandoffParts, err error) {
			p, err := shared.Open()
			if err != nil {
				return none, err
			}
			worker, err := agents()
			if err != nil {
				return none, err
			}
			origin := parent.Origin(chats)
			may, err := access.New(access.Deps{Origin: origin, Work: worker, Agents: granting, Clock: systemclock.System{}})
			if err != nil {
				return none, err
			}
			looks, err := observation.New(observation.Deps{Origin: origin, Journal: p.Journal(), Lifetime: p, Access: may, Grants: grants, Clock: systemclock.System{}})
			if err != nil {
				return none, err
			}
			changes, err := effect.New(effect.Deps{Origin: origin, Journal: p.Journal(), Lifetime: p, Access: may, Observation: looks,
				Projects:  worker,
				Revisions: codexclient.Revisions{}, IDs: id.Random{}, Clock: systemclock.System{}, Budget: deadlines, Launched: launched})
			return capability.HandoffParts{
				Origin:  origin,
				Journal: p.Journal(), Lifetime: p, Access: may, Observation: looks, Projects: worker, Effects: changes}, err
		}})
	served := handoff.Deps{Rights: a.rights, Run: run, Grants: grants, Budget: deadlines, Revisions: codexclient.Revisions{},
		Clock: systemclock.System{}, WithDeadline: context.WithDeadline}
	// The owner's stop reaches the same server where this run remembers no way.
	owners := grants.Owners(measured)
	owners.Reach, owners.Home = func() (capability.AgentReach, error) {
		return agents()
	}, codexHome
	return run, served, owner.New(owner.Deps{Run: run, Ways: owners, Budget: deadlines, Clock: systemclock.System{}})
}

// CodexCalls is the search for the local Codex, which every launch has.
func CodexCalls(discovery codex.Discovery) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { codex.New(discovery).Register(server) },
		Procedures: []string{taskv1connect.CodexServiceDiscoverProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{codex.Methods(opened)}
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
func ModelCalls(holder *model.Service, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { modelrpc.New(holder).Register(server) },
		Procedures: []string{taskv1connect.ModelServiceRollbackProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(holder != nil, func() map[string]envelope.Method { return modelrpc.Methods(opened, claim) })}
		},
	}
}

// RouteCalls is the approval of the Codex route, where this launch has a connection.
// claim spends an effect's operation ID.
func RouteCalls(routes *route.Service, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { routerpc.New(routes).Register(server) },
		Procedures: []string{taskv1connect.RouteServiceApproveProcedure, taskv1connect.RouteServiceRevokeProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(routes != nil, func() map[string]envelope.Method { return routerpc.Methods(opened, claim) })}
		},
	}
}

// HandoffCalls is the tasks that no Chat turn started, for one connector slot: what the
// owner granted decides which of the methods it has.
func HandoffCalls(tasks *handoff.Service) invocation.Group {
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
			return []map[string]envelope.Method{
				envelope.When(handoff.Rights(tasks).See, func() map[string]envelope.Method { return handoffrpc.Reads(opened) }),
				envelope.When(handoff.Rights(tasks).Creates(), func() map[string]envelope.Method { return handoffrpc.Starts(opened) }),
				envelope.When(handoff.Rights(tasks).Controls(), func() map[string]envelope.Method { return handoffrpc.Changes(opened) }),
			}
		},
	}
}

// HandoffOwnerCalls is the same tasks for their owner, where this launch has a handoff.
func HandoffOwnerCalls(owned *owner.Service) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { handoffrpc.NewOwner(owned).Register(server) },
		Procedures: []string{taskv1connect.OwnerServiceListProcedure, taskv1connect.OwnerServiceReleaseProcedure, taskv1connect.OwnerServiceStopProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(owned != nil, func() map[string]envelope.Method { return handoffrpc.OwnerMethods(opened) })}
		},
	}
}
