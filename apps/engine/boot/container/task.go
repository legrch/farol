package container

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	documentpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	agentapp "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/agent"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	discoverapp "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/discover"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/effect"
	handoffcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/observation"
	publicationapp "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/publication"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	ownersvc "github.com/legrch/farol/apps/engine/modules/task/app/services/owner"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	routesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	settingsapp "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	sourceapp "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	modelct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
	settingsct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	taskchild "github.com/legrch/farol/apps/engine/modules/task/infra/child"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	progress "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/signature"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	modelnative "github.com/legrch/farol/apps/engine/modules/task/infra/policy"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/scratch"
	settingsnative "github.com/legrch/farol/apps/engine/modules/task/infra/settings"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/pkg/invocation"
)

// taskOwners are the owners of Task.
type taskOwners struct {
	handoff       *handoffcap.Capability
	owner         *ownersvc.Service
	modelRollback *modelsvc.Service
	codexRoute    *routesvc.Service
}

// task is Task's owners.
func (r *container) task() *taskOwners { return &r.tasks }

// ServeMethods is the part of the serve registry that needs no native runtime, so
// a launch-less serve has it too: Task's model policy, model catalogue and search
// for Codex, and the desktop's calls of tunnel.
func ServeMethods(tunnel *tunnelcap.Capability, desktop *tunnelsvc.Service) (map[string]envelope.Method, error) {
	decoder := modelnative.JSONDecoder{}
	return invocation.Open(bind.Codex(codexDiscovery(nil)), bind.Tunnel(desktop, tunnel), bind.Policy(modelapp.NewCatalogue(modelPolicy(), decoder)))
}

// modelPolicy is a new policy of the models that Farol may ask Codex for. Each
// caller keeps its own for as long as it lives.
func modelPolicy() *modelapp.Service {
	return modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
}

// codexDiscovery looks for Codex in this account's places. pick runs a found one
// where the caller resolves it, and is nil where it only searches.
func codexDiscovery(pick clientport.CodexPick) *discoverapp.Capability {
	return discoverapp.New(discoverapp.Dependencies{Places: filesystem.Places(runtime.GOARCH), Files: filesystem.Executables{},
		Signatures: signature.New(), Probe: pick, WithTimeout: context.WithTimeout})
}

// taskReaders answers in process what the settings writer asks of Task.
func taskReaders() (documentpeer.Tasks, documentpeer.Models) {
	policy := modelPolicy()
	current := settingsct.New(settingsapp.New(settingsnative.JSONDecoder{}, modelapp.Identities{Policy: policy}, settingsnative.JSONComparator{}))
	return documentpeer.Tasks{Settings: current}, documentpeer.Models{Policy: modelct.New(policy)}
}

// taskCodex is the one Codex of a run: the check behind its grants, the clients
// those grants cover and the clock of both.
type taskCodex struct {
	verifier func() codexclient.SelectionVerifier
	native   *codexclient.Native
	now      func() time.Time
}

func newTask(lifetime context.Context, owned *container) *taskArea {
	return &taskArea{lifetime: lifetime, owned: owned}
}

// taskArea wires the handoff of this backend.
type taskArea struct {
	lifetime context.Context
	owned    *container
	// home is the account's and directory the state directory: the agents' side of
	// the handoff works in them.
	home, directory string
	// read is the launch's selection; only a launch that made one asks for it.
	read tasklaunch.Read

	codex  assembly.Once[taskCodex]
	shared assembly.Once[*profilesvc.Shared[*TaskProfile]]
}

// compose wires the handoff of a launch over its one lifetime.
func (a *taskArea) compose(r *container, read tasklaunch.Read) {
	a.read = read
	r.task().handoff, r.computer().ingress.handoff, r.task().owner = a.handoff(documentpeer.Measured(settingscap.Measurements{Settings: r.computer().settings}.Last))
	// Only a launch that may start tasks publishes the proofs that offer it.
	// Without that the owner may still have to stop a task an earlier one made.
	settingscap.Measures(r.computer().settings, read.Handoff.Starts(), taskchild.Owed(a.owned.profile, taskrepo.Unfinished))
}

func (a *taskArea) codexOf() taskCodex {
	return a.codex.Get(func() taskCodex {
		native := codexclient.NewNative()
		return taskCodex{native.Verifier, native, time.Now}
	})
}

// sharedLifetime is the run's one Task lifetime and its scratch.
func (a *taskArea) sharedLifetime() *profilesvc.Shared[*TaskProfile] {
	return a.shared.Get(func() *profilesvc.Shared[*TaskProfile] {
		qualified, chats, clients := a.owned.profile, a.owned.chat().conversations, a.codexOf().native.Clients
		return profilesvc.NewShared(scratch.Selected{Resource: scratch.New(a.read.TrustedTemp)}, func() (*TaskProfile, error) {
			return OpenTaskProfile(qualified, chats.Peer(), chats.Owner(), chats, clients)
		}, context.WithTimeout)
	})
}

// TaskCurrentSource derives what a publication carries for Task from the saved
// facts of its request.
func TaskCurrentSource() *sourcect.Contract {
	policy := modelPolicy()
	return sourcect.New(sourceapp.New(settingsnative.JSONDecoder{}, modelapp.Models{Policy: policy}))
}

// TaskCarrier derives what a publication of one profile carries for Task: the
// saved facts source answers for, joined with the approval published with them.
func TaskCarrier(profileID string, source publicationpeer.Resolver) documentpeer.Carrier {
	joined := publicationapp.New(publicationpeer.Sources{Owner: source}, profileID)
	return documentpeer.Carrier{Task: publicationpeer.Carrier{Join: joined}}
}

// handoff composes the task methods of the connector where the launch turned
// them on, and the owner's own methods of the host pipe with or without that.
// Nothing opens until the first call. measured is what the desktop proved last of
// its Codex, which the owner's stop asks in every launch.
func (a *taskArea) handoff(measured func() *sourcect.Controls) (*handoffcap.Capability, handoffsvc.Dependencies, *ownersvc.Service) {
	shared, current, chats := a.sharedLifetime(), a.owned.computer().ingress, a.owned.chat().conversations
	grants := taskPublication(current.published).Handoff(a.read, shared.Scratch, a.codexOf().verifier, a.codexOf().now)
	deadlines := budget.New(time.Now, context.WithDeadline)
	turns, unbuilt := turn.New(intent.Fingerprint, progress.NewProgress, deadlines)
	published := publicationpeer.Agents{Publication: taskPublication(current.published), Settings: settingsnative.JSONDecoder{}, Now: time.Now}
	// The commands of the daemon and the checks and connections of Codex work in
	// folders of their own: the scratch of the clients has to stay empty.
	work, codexHome := filepath.Join(a.directory, "codex-agent"), filepath.Join(a.home, ".codex")
	daemon := codexclient.NewDaemon(a.home, work, signature.New())
	discovery := codexDiscovery(probe.New(work))
	// Both openings share one agent capability, which is inert until a read asks it.
	agents := sync.OnceValues(func() (*agentapp.Capability, error) {
		return agentapp.New(a.lifetime, agentapp.Dependencies{Publication: published,
			Hosts:  discovery,
			Daemon: daemon, Connections: codexclient.NewConnections(work), Folders: codexclient.Folders{},
			Models:    modelapp.AgentModels{Policy: modelPolicy()},
			ProfileID: parentpeer.Origin(chats).ProfileID, HostID: a.read.HostID, Home: codexHome, WithTimeout: context.WithTimeout})
	})
	granting := &publicationpeer.AgentGrants{Agents: published, HostID: a.read.HostID, Home: codexHome, Scratch: shared.Scratch,
		Verifier: a.codexOf().verifier, Now: a.codexOf().now, Retained: grants.Retained}
	run := handoffcap.New(handoffcap.Dependencies{Rights: a.read.Handoff, Retire: retireAgents(agents, daemon, discovery, shared.Retire),
		Clock: systemclock.System{}, WithDeadline: context.WithDeadline,
		Open: func(launched func()) (none capability.HandoffParts, err error) {
			p, err := shared.Open()
			err = cmp.Or(unbuilt, err)
			if err != nil {
				return none, err
			}
			served, err := profilesvc.NewHandoff(p.service(), turns)
			if err != nil {
				return none, err
			}
			agent, err := agents()
			if err != nil {
				return none, err
			}
			origin := parentpeer.Origin(chats)
			may, err := access.New(access.Dependencies{Origin: origin, Work: agent, Agents: granting, Clock: systemclock.System{}})
			if err != nil {
				return none, err
			}
			journal := profilesvc.Held(p, func(p *TaskProfile) repo.ProfileJournal { return p.journal })
			looks, err := observation.New(observation.Dependencies{Origin: origin, Journal: journal, Lifetime: served, Access: may, Grants: grants, Clock: systemclock.System{}})
			if err != nil {
				return none, err
			}
			changes, err := effect.New(effect.Dependencies{Origin: origin, Journal: journal, Lifetime: served, Access: may, Observation: looks,
				Revisions: codexclient.Revisions{}, IDs: id.Random{}, Clock: systemclock.System{}, Budget: deadlines, Launched: launched})
			return capability.HandoffParts{
				Origin:  origin,
				Journal: journal, Lifetime: served, Access: may, Observation: looks, Effects: changes}, err
		}})
	served := handoffsvc.Dependencies{Rights: a.read.Handoff, Run: run, Grants: grants, Budget: deadlines, Revisions: codexclient.Revisions{},
		Clock: systemclock.System{}, WithDeadline: context.WithDeadline}
	return run, served, ownersvc.New(ownersvc.Dependencies{Run: run, Ways: grants.Owners(measured), Budget: deadlines, Clock: systemclock.System{}})
}

// agentDrain bounds the wait for the end of the agents' side: the handoff's
// whole retirement has 9 seconds, of which changes may take 5.
const agentDrain = 2 * time.Second

// retireAgents ends the agents' side of the handoff before next ends the lifetime
// and its clients: the preparation under way first, then the daemon's commands,
// then the reads of the search for Codex, all within agentDrain. next runs under
// ctx also where that end was not confirmed.
func retireAgents(agents func() (*agentapp.Capability, error), daemon *codexclient.Daemon, discovery *discoverapp.Capability,
	next func(context.Context, func(context.Context) bool) error) func(context.Context, func(context.Context) bool) error {
	return func(ctx context.Context, join func(context.Context) bool) error {
		bounded, cancel := context.WithTimeout(ctx, agentDrain)
		defer cancel()
		agent, err := agents()
		if err != nil {
			// An agent capability that could not be made has nothing to end.
			stopped := daemon.Close(bounded)
			drained := discovery.Close(bounded)
			return errors.Join(stopped, drained, next(ctx, join))
		}
		closed := agent.Close(bounded)
		stopped := daemon.Close(bounded)
		drained := discovery.Close(bounded)
		return errors.Join(closed, stopped, drained, next(ctx, join))
	}
}
