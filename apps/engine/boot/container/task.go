package container

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	policypeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/policy"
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
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/signature"
	"github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/infra/repos/child"
	"github.com/legrch/farol/apps/engine/modules/task/infra/repos/scratch"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/pkg/invocation"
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
	return invocation.Open(bind.Codex(codexDiscovery(nil)), bind.Tunnel(desktop, conduit), bind.Policy(policy.NewCatalogue(modelPolicy(), decoder)))
}

// modelPolicy is a new policy of the models that Farol may ask Codex for. Each
// caller keeps its own for as long as it lives.
func modelPolicy() *policy.Service {
	return policy.New(policyclient.JSONDecoder{}, policyclient.SHA256Digester{}, policy.Providers())
}

// codexDiscovery looks for Codex in this account's places. pick runs a found one
// where the caller resolves it, and is nil where it only searches.
func codexDiscovery(pick client.CodexPick) *discover.Capability {
	return discover.New(discover.Dependencies{Places: filesystem.Places(runtime.GOARCH), Files: filesystem.Executables{},
		Signatures: signature.New(), Probe: pick, WithTimeout: context.WithTimeout})
}

// taskReaders answers in process what the settings writer asks of Task.
func taskReaders() (policypeer.Tasks, policypeer.Models) {
	rule := modelPolicy()
	current := settingsapi.New(settings.New(settingsclient.JSONDecoder{}, policy.Identities{Policy: rule}, settingsclient.JSONComparator{}))
	return policypeer.Tasks{Settings: current}, policypeer.Models{Policy: policyapi.New(rule)}
}

// taskCodex is the one Codex of a run: the check behind its grants, the clients
// those grants cover and the clock of both.
type taskCodex struct {
	verifier func() codex.SelectionVerifier
	native   *codex.Native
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
	r.task().handoff, r.computer().ingress.handoff, r.task().owner = a.handoff(policypeer.Measured(r.computer().settings.Measured))
	// Only a launch that may start tasks publishes the proofs that offer it.
	// Without that the owner may still have to stop a task an earlier one made.
	r.computer().settings.Measure(a.rights.Starts(), child.Owed(a.owned.profile, taskrepo.Unfinished))
}

func (a *taskArea) codexOf() taskCodex {
	return a.codex.Get(func() taskCodex {
		native := codex.NewNative()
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
func TaskCurrentSource() *sourceapi.Contract {
	rule := modelPolicy()
	return sourceapi.New(source.New(settingsclient.JSONDecoder{}, policy.Models{Policy: rule}))
}

// TaskCarrier derives what a publication of one profile carries for Task: the
// saved facts source answers for, joined with the approval published with them.
func TaskCarrier(profileID string, origin publicationpeer.Resolver) policypeer.Carrier {
	joined := publication.New(publicationpeer.Sources{Owner: origin}, profileID)
	return policypeer.Carrier{Task: publicationpeer.Carrier{Join: joined}}
}

// handoff composes the task methods of the connector where the launch turned
// them on, and the owner's own methods of the host pipe with or without that.
// Nothing opens until the first call. measured is what the desktop proved last of
// its Codex, which the owner's stop asks in every launch.
func (a *taskArea) handoff(measured func() *sourceapi.Controls) (*handoffcap.Capability, handoff.Dependencies, *owner.Service) {
	shared, current, chats := a.sharedLifetime(), a.owned.computer().ingress, a.owned.chat().conversations
	grants := taskPublication(current.published).Handoff(a.read.HostID, a.rights, shared.Scratch, a.codexOf().verifier, a.codexOf().now)
	deadlines := budget.New(time.Now, context.WithDeadline)
	published := publicationpeer.Agents{Publication: taskPublication(current.published), Settings: settingsclient.JSONDecoder{}, Now: time.Now}
	work, codexHome := codex.WorkFolder(a.directory), codex.Home(a.home)
	daemon := codex.NewDaemon(a.home, work, signature.New())
	discovery := codexDiscovery(probe.New(work))
	// Both openings share one agent capability, which is inert until a read asks it.
	agents := sync.OnceValues(func() (*agent.Capability, error) {
		return agent.New(a.lifetime, agent.Dependencies{Publication: published,
			Hosts:  discovery,
			Daemon: daemon, Connections: codex.NewConnections(work), Folders: codex.Folders{},
			Models:    policy.AgentModels{Policy: modelPolicy()},
			ProfileID: parent.Origin(chats).ProfileID, HostID: a.read.HostID, Home: codexHome, WithTimeout: context.WithTimeout})
	})
	granting := &publicationpeer.AgentGrants{Agents: published, HostID: a.read.HostID, Home: codexHome, Scratch: shared.Scratch,
		Verifier: a.codexOf().verifier, Now: a.codexOf().now, Retained: grants.Retained}
	run := handoffcap.New(handoffcap.Dependencies{Rights: a.rights, Clock: systemclock.System{}, WithDeadline: context.WithDeadline,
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
			may, err := access.New(access.Dependencies{Origin: origin, Work: worker, Agents: granting, Clock: systemclock.System{}})
			if err != nil {
				return none, err
			}
			looks, err := observation.New(observation.Dependencies{Origin: origin, Journal: p.Journal(), Lifetime: p, Access: may, Grants: grants, Clock: systemclock.System{}})
			if err != nil {
				return none, err
			}
			changes, err := effect.New(effect.Dependencies{Origin: origin, Journal: p.Journal(), Lifetime: p, Access: may, Observation: looks,
				Projects:  worker,
				Revisions: codex.Revisions{}, IDs: id.Random{}, Clock: systemclock.System{}, Budget: deadlines, Launched: launched})
			return capability.HandoffParts{
				Origin:  origin,
				Journal: p.Journal(), Lifetime: p, Access: may, Observation: looks, Projects: worker, Effects: changes}, err
		}})
	served := handoff.Dependencies{Rights: a.rights, Run: run, Grants: grants, Budget: deadlines, Revisions: codex.Revisions{},
		Clock: systemclock.System{}, WithDeadline: context.WithDeadline}
	// The owner's stop reaches the same server where this run remembers no way.
	owners := grants.Owners(measured)
	owners.Reach, owners.Home = func() (capability.AgentReach, error) {
		return agents()
	}, codexHome
	return run, served, owner.New(owner.Dependencies{Run: run, Ways: owners, Budget: deadlines, Clock: systemclock.System{}})
}
