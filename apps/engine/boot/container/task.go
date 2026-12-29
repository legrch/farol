package container

import (
	"context"
	"log"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	contextct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	contextpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/continuity"

	"github.com/legrch/farol/apps/engine/boot/bind"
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
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	discoverapp "github.com/legrch/farol/apps/engine/modules/task/app/services/discover"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	settingsapp "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/workflow"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	controlct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	modelct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/policy"
	reservationct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/reservation"
	settingsct "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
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
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	processpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/process"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	modelnative "github.com/legrch/farol/apps/engine/modules/task/infra/policy"
	registryrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/scratch"
	settingsnative "github.com/legrch/farol/apps/engine/modules/task/infra/settings"
	workflowrt "github.com/legrch/farol/apps/engine/modules/task/infra/workflow"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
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
		held, err := root.Held(context.Background(), publication.HeldQuery{State: true, Known: true})
		if err != nil {
			held = &publication.HeldResult{}
		}
		return publicationpeer.Named(held.Known.Carried())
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
				Admit: processpeer.Admit(processct.NewAdmission(operation, issuer, preparer, reservations, clock, &sync.Mutex{}))})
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

// TaskProfile joins one backend's trusted values to Task's profile lifetime,
// which owns the journal owners, the original clients, the dispatch recheck and
// close. nativeRuntime must not expose it until trusted selection is connected.
type TaskProfile struct {
	lifetime *profilesvc.Service
	chat     *ChatIngress
	journal  *taskrepo.Profile
}

// OpenTaskProfile uses only the selected profile's already qualified fixed Task
// child, and opens its clients from the composition that holds the grant's check.
// It never creates a missing profile child or restores active admissions.
// Physical storage qualification/exclusive old-writer handoff are separate gates.
func OpenTaskProfile(qualified *profile.Qualified, peer wire.Context, owner string, chat *ChatIngress, clients *codexclient.ProfileClients) (*TaskProfile, error) {
	journal, err := taskchild.Open(bound(peer, owner, chat), peer.ProfileId, qualified, taskrepo.OpenSelected, taskchild.Refusals{Refuse: profilesvc.Refuse, Classify: profilesvc.RuntimeFailure})
	if err != nil {
		return nil, err
	}
	owned := &taskrepo.Profile{Journal: journal, Retire: journal.Close}
	return NewTaskProfile(TaskLifetime(peer, owner, chat, owned, clients, &sync.Mutex{}, &atomic.Bool{}), chat, owned), nil
}

// TaskLifetime is Task's lifetime of one profile over its journal and clients.
// gate and closed are the lock and the closed mark of that lifetime alone.
func TaskLifetime(peer wire.Context, owner string, chat *ChatIngress, journal *taskrepo.Profile, clients *codexclient.ProfileClients, gate *sync.Mutex, closed *atomic.Bool) *profilesvc.Service {
	chats := parentpeer.Chats(func(handle string) (parentpeer.Turn, error) {
		h, err := chat.Get(handle)
		if err != nil {
			return parentpeer.Turn{}, err
		}
		return parentpeer.Turn{Binding: h.Binding, Admission: h.Conversation.Admission}, nil
	})
	return profilesvc.New(profilesvc.Dependencies{OwnerID: owner, ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration,
		Bound:   func() bool { return bound(peer, owner, chat) },
		Journal: journal, Clients: clients, Chats: chats, Gate: gate, Closed: closed,
		Missing: taskchild.Missing, Refuse: profilesvc.Refuse, Classify: profilesvc.RuntimeFailure})
}

// bound reports that peer, owner and chat still name one backend.
func bound(peer wire.Context, owner string, chat *ChatIngress) bool {
	return profilesvc.Bound(peer, owner, chat, profilesvc.Judges[wire.Context]{Owner: envelope.ValidID, Missing: taskchild.Missing,
		Peer: func(peer wire.Context) error { return envelope.ValidateValue("Context", peer) }})
}

// NewTaskProfile serves one lifetime with the Chat and the journal it was built
// over.
func NewTaskProfile(lifetime *profilesvc.Service, chat *ChatIngress, journal *taskrepo.Profile) *TaskProfile {
	return &TaskProfile{lifetime: lifetime, chat: chat, journal: journal}
}

// SelectCodex composes the selected turn's facade inside Task's selection. A
// turn is trusted Root selection, never a renderer or wire body.
func (p *TaskProfile) SelectCodex(ctx context.Context, turn capability.ProfileTurn) (*delegation.Ingress, error) {
	return delegation.Select(ctx, p != nil, p.service(), turn, func(route repo.SelectedJournal, client clientport.ProfileClient, authority peerport.Authority) (*delegation.Ingress, error) {
		return NewTaskIngress(delegation.Inputs{Route: taskrepo.ProfileRoute(route), Binding: turn.Selection.Binding(), Authority: authority, Delivery: turn.Delivery, Codex: codexclient.ForChat(codexclient.ProfileClient(client))}, controlct.Parent(turn.Parent))
	})
}

func (p *TaskProfile) service() *profilesvc.Service {
	return profilesvc.Held(p, func(p *TaskProfile) *profilesvc.Service { return p.lifetime })
}

// Available lets the delegation surface refuse a closed profile.
func (p *TaskProfile) Available(ctx context.Context) error {
	_, err := p.service().Available(ctx, profilesvc.AvailableQuery{})
	return err
}

// Close retires the Task lifetime; the outer profile owner stays open.
func (p *TaskProfile) Close(ctx context.Context) error {
	return profilesvc.Retire(ctx, p != nil, p.service())
}

// NewWorkflow captures a workflow over turns this profile already selected. No
// production code calls it, and nativeRuntime neither exposes nor activates it.
func (p *TaskProfile) NewWorkflow(ctx context.Context, in profilesvc.CaptureCommand) (*profilesvc.Workflow, error) {
	return profilesvc.CaptureWorkflow(ctx, p.service(), profilesvc.WorkflowDependencies{
		Chats: parentpeer.Entries(func(handle string) (parentpeer.Entry, error) {
			h, err := p.chat.Get(handle)
			return parentpeer.Entry{ID: h.ID, Binding: h.Binding, Conversation: h.Conversation}, err
		}),
		Stores:   func() (repo.WorkflowStore, bool) { return workflowrt.Held(p.journal) },
		Controls: workflowrt.Controls{},
		Runners:  workflowrt.Runners(workflow.Engines(workflowrt.JSONOutputs{})),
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

// taskPublication is Task's view of a root's publication; a missing root has
// none.
func taskPublication(published *publicationct.Contract) publicationpeer.Publication {
	return publicationpeer.New(published, envelope.ValidID)
}

// PublishedCodexTurn names the publication a Task turn is selected over. Its
// origin is read from the publication, never supplied; the lifetime that receives
// the command compares it with its own. No production code selects a turn yet.
func (p *TaskProfile) PublishedCodexTurn(current *publicationct.Contract, turn codexclient.PublishedTurn) profilesvc.PublishedCommand {
	published := taskPublication(current)
	return profilesvc.PublishedCommand{Origin: published.Origin(), Source: published.Turn(turn)}
}

// claimRead names the publication the lifetime's one read is claimed over.
func (p *TaskProfile) claimRead(current *publicationct.Contract, read codexclient.ProfileRead) profilesvc.ClaimCommand {
	published := taskPublication(current)
	return profilesvc.ClaimCommand{Origin: published.Origin(), Source: published.Read(read)}
}

// NewTaskReads joins the selected read to the lifetime open returns and to this
// publication, over the scratch of each selection.
func NewTaskReads(current *publicationct.Contract, read codexclient.ProfileRead, open func() (*TaskProfile, error)) *profilesvc.Reads {
	return &profilesvc.Reads{Published: current != nil, Port: codexclient.ClaimedPort,
		Open: func() (*profilesvc.Service, func(store.SelectedScratch) profilesvc.ClaimCommand, error) {
			p, err := open()
			return p.service(), func(root store.SelectedScratch) profilesvc.ClaimCommand { return p.claimRead(current, read.Over(root)) }, err
		}}
}

// taskCodex is the one Codex of a run: the read and what its grant covers.
type taskCodex struct {
	read   codexclient.ProfileRead
	native *codexclient.Native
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
	r.ingress.codexRead = selectedRead(read.HostID, thread.ReaderFunc(r.ReadSelectedCodex))
	r.handoff = a.handoff(documentpeer.Measured(settingssvc.Measurements{Settings: r.settings}.Last))
	r.ingress.handoff = r.handoff
	// Only a launch that may control tasks publishes the proofs that offer it.
	// Without that the owner may still have to stop a task an earlier one made.
	r.measures(read.Handoff.Control, taskchild.Owed(a.owned.profile, taskrepo.Unfinished))
}

// handedOff looks for an unfinished task of the handoff in the journal, also in a
// launch that turned none on: an earlier one may have left it. Whether this one
// did is known once the start composed it, so it is asked with every look.
func (r *nativeRuntime) handedOff() func() string {
	return taskchild.Remaining(r.profile, taskrepo.HandedOff, func() bool { return r.handoff.Serves() }, &r.handedOffSeen)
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
	parts := registry.Dependencies{Clock: clock.System{}, IDs: id.Random{}, Log: log.Default(), Gate: &sync.Mutex{}, Contexts: contextpeer.New(contexts)}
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
