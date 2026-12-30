package container

import (
	"context"
	"log"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	contextct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	execution "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	documentpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/policy"
	reservationpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/reservation"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	discoverapp "github.com/legrch/farol/apps/engine/modules/task/app/services/discover"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	settingsapp "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	sourceapp "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/workflow"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	modelct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
	reservationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/reservation"
	settingsct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/delegation"
	selectionrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/selection"
	taskchild "github.com/legrch/farol/apps/engine/modules/task/infra/child"
	claude "github.com/legrch/farol/apps/engine/modules/task/infra/clients/claude"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	progress "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/signature"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/apps/engine/modules/task/infra/lease"
	contextpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/continuity"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	processpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/process"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	modelnative "github.com/legrch/farol/apps/engine/modules/task/infra/policy"
	registryrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/scratch"
	settingsnative "github.com/legrch/farol/apps/engine/modules/task/infra/settings"
	workflowrt "github.com/legrch/farol/apps/engine/modules/task/infra/workflow"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// ServeMethods is the part of the serve registry that needs no native runtime, so
// a launch-less serve has it too: Task's model policy, model catalogue and search
// for Codex, and the desktop's calls of tunnel.
func ServeMethods(tunnel *tunnelsvc.Service) (map[string]envelope.Method, error) {
	decoder := modelnative.JSONDecoder{}
	return invocation.Open(bind.Codex(codexDiscovery()), bind.Tunnel(tunnel), bind.Policy(modelapp.NewCatalogue(modelPolicy(), decoder)))
}

// modelPolicy is a new policy of the models that Farol may ask Codex for. Each
// caller keeps its own for as long as it lives.
func modelPolicy() *modelapp.Service {
	return modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
}

// codexDiscovery looks for Codex in this account's places.
func codexDiscovery() *discoverapp.Service {
	return discoverapp.New(discoverapp.Dependencies{Places: filesystem.Places(runtime.GOARCH), Files: filesystem.Executables{},
		Signatures: signature.New(), WithTimeout: context.WithTimeout})
}

// taskReaders answers in process what the settings writer asks of Task.
func taskReaders() (documentpeer.Tasks, documentpeer.Models) {
	policy := modelPolicy()
	current := settingsct.New(settingsapp.New(settingsnative.JSONDecoder{}, modelapp.Identities{Policy: policy}, settingsnative.JSONComparator{}))
	return documentpeer.Tasks{Settings: current}, documentpeer.Models{Policy: modelct.New(policy)}
}

// selectedRead is the launcher's read of one host over a published reader.
func selectedRead(hostID string, reader thread.Reader) *selection.HostRead {
	return &selection.HostRead{HostID: hostID, Reader: codexclient.SelectedPort(reader)}
}

// codexMethods is the selected Codex read of one connector slot, sealed to the
// current publication under the slot owner's gate; each socket operation takes
// its own read lease of the slot. The handoff is served beside it; handoff is nil
// where no launch composed one.
func codexMethods(lifetime context.Context, root *publication.Service, read *selection.HostRead, handoff *handoffsvc.Run, slot *sessionsvc.Slot[*ConnectorParts]) (map[string]envelope.Method, *connectordomain.CodexRead, error) {
	parts := slot.Attachment()
	sealed := read.Open(lifetime, selection.SlotDependencies{WithDeadline: context.WithDeadline, Lease: parts.Route.LendRead, Owner: codexclient.PublishedOwner(connectorsvc.Lent{Owner: parts.Owner}.WithPublication, func() (*codexclient.AuthoritySnapshot, controlct.Reference, error) {
		return publicationpeer.Named(publicationct.Carried(root))
	})})
	methods, err := invocation.Open(bind.Selection(sealed), handoffGroup(handoff, parts))
	return methods, connectorinfra.SelectedRead(selectionrpc.Selection(sealed)), err
}

// NewTaskRuntime composes one turn's runtime over the provider its binding
// names. Existing Service/Owner behavior owns every later effect and reconnect.
func NewTaskRuntime(in delegation.Inputs) (*delegation.Runtime, error) {
	return delegation.Open(in, intent.Fingerprint, progress.NewProgress)
}

// NewTaskIngress builds the selected runtime and hands its contracts and values
// to the delegation adapter.
func NewTaskIngress(in delegation.Inputs, parent controlct.Parent) (*delegation.Ingress, error) {
	if err := delegation.CheckParent(parent); err != nil {
		return nil, err
	}
	runtime, err := NewTaskRuntime(in)
	if err != nil {
		return nil, err
	}
	return delegation.NewIngress(delegation.Selected{Admission: runtime.Admission(), Control: runtime.Control(), Observation: runtime.Observation(), Scope: in.Route.Selection(), Binding: in.Binding, Parent: parent})
}

// NewClaudeHost is Task's deferred Claude host over one Computer execution. Nil
// reservations select the durable one of the turn's route. The issuer captures
// the SAME Task admission facade and Computer ceiling; production must supply
// qualified native preparation and a fresh route-specific recheck, and composes
// no host yet.
func NewClaudeHost(issuer *execution.Service, preparer processsvc.InvocationPreparer, reservations processsvc.Reservation, clock computerport.Clock,
	recheck func(context.Context, claude.Selection) (task.Capabilities, error), output func(context.Context, task.Reference, string) error) claude.NativeHost {
	return claude.DeferredHost[processsvc.Reservation]{Refusals: taskchild.Refusals{Refuse: profilesvc.Refuse, Classify: profilesvc.RuntimeFailure}, Reservations: reservations, Durable: TaskReservation, Prerequisites: []any{issuer, preparer, clock, recheck},
		Compose: func(selected claude.Selection, operation string, reservations processsvc.Reservation) (clientport.Provider, error) {
			return claude.NewProvider(claude.ProviderOptions{Selection: selected, OperationID: operation, Recheck: recheck, Output: output, Clock: clock.Now,
				Admit: processpeer.Admit(processct.NewAdmission(operation, execution.Borrow(issuer), preparer, reservations, clock, &sync.Mutex{}))})
		}}
}

// TaskReservation is the durable launch reservation of the selected route.
func TaskReservation(route repo.SelectedReservation) (processsvc.Reservation, error) {
	selected, err := reservationct.New(route)
	published, err := reservationpeer.New(selected, err, profilesvc.Refuse)
	if err != nil {
		return nil, err
	}
	return published, nil
}

// NewWorkflow captures a workflow over turns this profile already selected. No
// production code calls it, and nativeRuntime neither exposes nor activates it.
func (p *TaskProfile) NewWorkflow(ctx context.Context, composer capability.WorkflowComposer, in profilesvc.CaptureCommand) (*profilesvc.Workflow, error) {
	return profilesvc.CaptureWorkflow(ctx, p.service(), profilesvc.WorkflowDependencies{
		Composer: composer, Chats: parentpeer.Workflow(func() parentpeer.Registry { return p.chat }),
		Stores:   func() (repo.WorkflowStore, bool) { return workflowrt.Held(p.journal) },
		Controls: workflowrt.Controls{}, Runners: workflowrt.Runners(workflow.Engines(workflowrt.JSONOutputs{})),
	}, in)
}

// NewTaskSelector joins Task's selector to a surface composed over the same
// profile. No production code calls it yet.
func NewTaskSelector(surface *delegation.Surface[capability.ProfileTurn], profile *TaskProfile) (*profilesvc.Selector, error) {
	lifetime := profile.service()
	addresses, err := delegation.NewSelector(surface, profile, lifetime)
	if err != nil {
		return nil, err
	}
	return profilesvc.NewSelector(lifetime, profilesvc.SelectorDependencies{Gate: &sync.Mutex{}, NewID: envelope.NewID, ValidID: envelope.ValidID, Surface: addresses.Handle})
}

// taskCodex is the one Codex of a run: the read and what its grant covers.
type taskCodex struct {
	read   codexclient.ProfileRead
	native *codexclient.Native
}

func newTask(lifetime context.Context, owned *owners) *taskArea {
	return &taskArea{lifetime: lifetime, owned: owned}
}

// taskArea wires the selected Codex read of this backend and the handoff.
type taskArea struct {
	lifetime context.Context
	owned    *owners
	// read is the launch's selection; only a launch that made one asks for it.
	read tasklaunch.Read

	codex  assembly.Once[taskCodex]
	shared assembly.Once[*profilesvc.Shared[*TaskProfile]]
	reads  assembly.Once[*selection.Service]
}

// SelectedCodex is what a backend takes from the Codex of one host: the read,
// with the check behind its grant, and the clients that grant covers.
func SelectedCodex(hostID string) (codexclient.ProfileRead, *codexclient.Native) {
	native := codexclient.NewNative()
	return codexclient.ProfileRead{HostID: hostID, Verifier: native.Verifier, Now: time.Now}, native
}

// compose wires the selected read of a launch and, where it turned it on, the
// handoff beside it, over one lifetime.
func (a *taskArea) compose(r *nativeRuntime, read tasklaunch.Read) {
	a.read = read
	r.codexRead = a.codexRead()
	read.OfferTurn(func(host string) { r.ingress.codexRead = selectedRead(host, thread.ReaderFunc(r.ReadSelectedCodex)) })
	r.handoff = a.handoff(documentpeer.Measured(settingssvc.Measurements{Settings: r.settings}.Last))
	r.ingress.handoff = r.handoff
	// Only a launch that may start tasks publishes the proofs that offer it.
	// Without that the owner may still have to stop a task an earlier one made.
	settingssvc.Measures(r.settings, read.Handoff.Starts(), taskchild.Owed(a.owned.profile, taskrepo.Unfinished))
}

func (a *taskArea) codexOf() taskCodex {
	return a.codex.Get(func() taskCodex {
		read, native := SelectedCodex(a.read.HostID)
		return taskCodex{read, native}
	})
}

// sharedLifetime is the run's one Task lifetime and its scratch.
func (a *taskArea) sharedLifetime() *profilesvc.Shared[*TaskProfile] {
	return a.shared.Get(func() *profilesvc.Shared[*TaskProfile] {
		qualified, chats, clients := a.owned.profile, a.owned.conversations, a.codexOf().native.Clients
		return profilesvc.NewShared(scratch.Selected{Resource: scratch.New(a.read.TrustedTemp)}, func() (*TaskProfile, error) {
			return OpenTaskProfile(qualified, chats.Peer(), chats.Owner(), chats, clients)
		}, context.WithTimeout)
	})
}

// codexRead is the launcher's selected read. Native startup must separately
// qualify this source and the profile before exposing reads.
func (a *taskArea) codexRead() *selection.Service {
	return a.reads.Get(func() *selection.Service {
		shared := a.sharedLifetime()
		return NewCodexRead(a.lifetime, shared.Scratch(), NewTaskReads(a.owned.ingress.published, a.codexOf().read, shared.Open))
	})
}

// liveTasks is the one owner of the live tasks of this run. It opens nothing
// until the host calls task.registry.open; a launch without a state directory
// gives it no repository, and that call is refused.
func (a *taskArea) liveTasks(state func(func(string) error) error, buildID string, contexts *contextct.Contract) (*registry.Service, error) {
	parts := registry.Dependencies{Clock: systemclock.System{}, IDs: id.Random{}, Log: log.Default(), Gate: &sync.Mutex{}, Contexts: contextpeer.New(contexts)}
	err := state(func(directory string) (err error) {
		parts.Repository, err = registryrepo.New(filepath.Join(directory, "live-tasks"))
		if err != nil {
			return err
		}
		parts.Lease, err = lease.NewAdmission(directory, buildID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return registry.New(parts), nil
}

// NewCodexRead is the one selected read of a backend over the scratch of each
// selection and the profiles that serve it.
func NewCodexRead(ctx context.Context, directory store.SelectedDirectory, profiles capability.SelectedProfiles) *selection.Service {
	return selection.New(ctx, selection.Dependencies{Scratch: directory, Profiles: profiles, Gate: &sync.Mutex{}, AfterFunc: context.AfterFunc, WithTimeout: context.WithTimeout, Now: time.Now})
}

// ReadSelectedCodex exposes only IncludeResult. Selection remains sealed by the
// original TaskProfile reader, which rechecks exact current authority around IO.
// Only the explicitly selected, admitted connector registers the read method.
// The ordinary host-pipe registry and real launcher do not activate this source.
func (r *nativeRuntime) ReadSelectedCodex(ctx context.Context, request thread.Request) (*thread.Response, error) {
	return thread.New(selection.Current(r, func(r *nativeRuntime) (bool, *selection.Service) { return r.lifetime.Closed(), r.codexRead })).Read(ctx, request)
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
	joined := publicationsvc.Profile{Publication: publicationsvc.New(publicationpeer.Sources{Owner: source}), ProfileID: profileID}
	return documentpeer.Carrier{Task: publicationpeer.Carrier{Join: joined}}
}

// handoff composes the task methods of the connector where the launch turned
// them on, and the owner's own methods of the host pipe with or without that.
// Nothing opens until the first call. measured is what the desktop proved last of
// its Codex, which the owner's stop asks in every launch.
func (a *taskArea) handoff(measured func() *sourcect.Controls) *handoffsvc.Run {
	shared, current, chats := a.sharedLifetime(), a.owned.ingress, a.owned.conversations
	grants := taskPublication(current.published).Handoff(a.read, shared.Scratch(), a.codexOf().native.Verifier, a.codexOf().read.Now)
	deadlines := budget.New(time.Now, context.WithDeadline)
	turns := tasksvc.Turns{Fingerprint: intent.Fingerprint, Progress: progress.NewProgress, Budget: deadlines}
	return handoffsvc.NewRun(handoffsvc.RunDependencies{Rights: handoffsvc.Rights(a.read.Handoff), Grants: grants, Budget: deadlines, Retire: shared.Retire,
		Clock: systemclock.System{}, WithDeadline: context.WithDeadline,
		Ways: grants.Owners(measured),
		Open: func() (none handoffsvc.Dependencies, err error) {
			p, err := shared.Open()
			if err != nil {
				return none, err
			}
			served, err := profilesvc.NewHandoff(p.service(), turns.Build)
			return handoffsvc.Dependencies{
				Origin:  parentpeer.Origin(chats),
				Journal: profilesvc.Held(p, func(p *TaskProfile) repo.ProfileJournal { return p.journal }), Lifetime: served, Grants: grants,
				Revisions: codexclient.Revisions{}, IDs: id.Random{}, Clock: systemclock.System{}}, err
		}})
}
