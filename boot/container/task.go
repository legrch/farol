package container

import (
	"context"
	"log"
	"maps"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/client"
	chatsaved "github.com/legrch/farol/modules/chat/app/services/conversation"
	chatoperation "github.com/legrch/farol/modules/chat/app/services/operation"
	chattask "github.com/legrch/farol/modules/chat/app/services/task"
	savedwire "github.com/legrch/farol/modules/chat/desktop/conversation"
	operationdesktop "github.com/legrch/farol/modules/chat/desktop/operation"
	taskdesktop "github.com/legrch/farol/modules/chat/desktop/task"
	"github.com/legrch/farol/modules/chat/domain/conversation"
	"github.com/legrch/farol/modules/chat/domain/operation"
	turnclock "github.com/legrch/farol/modules/chat/infra/clock"
	"github.com/legrch/farol/modules/chat/infra/gate"
	stagingrepo "github.com/legrch/farol/modules/chat/infra/repos/staging"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	approvalct "github.com/legrch/farol/modules/computer/contracts/approval"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	publicationct "github.com/legrch/farol/modules/computer/contracts/publication"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	policydesktop "github.com/legrch/farol/modules/computer/desktop/policy"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	reservationpeer "github.com/legrch/farol/modules/computer/infra/peer/reservation"
	"github.com/legrch/farol/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/modules/task/app/ports/peer"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/app/ports/store"
	discoverapp "github.com/legrch/farol/modules/task/app/services/discover"
	modelapp "github.com/legrch/farol/modules/task/app/services/policy"
	profilesvc "github.com/legrch/farol/modules/task/app/services/profile"
	"github.com/legrch/farol/modules/task/app/services/registry"
	"github.com/legrch/farol/modules/task/app/services/selection"
	settingsapp "github.com/legrch/farol/modules/task/app/services/settings"
	sourceapp "github.com/legrch/farol/modules/task/app/services/source"
	"github.com/legrch/farol/modules/task/app/services/workflow"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	modelct "github.com/legrch/farol/modules/task/contracts/policy"
	reservationct "github.com/legrch/farol/modules/task/contracts/reservation"
	settingsct "github.com/legrch/farol/modules/task/contracts/settings"
	sourcect "github.com/legrch/farol/modules/task/contracts/source"
	"github.com/legrch/farol/modules/task/contracts/thread"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/modules/task/desktop/discover"
	"github.com/legrch/farol/modules/task/desktop/model"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	"github.com/legrch/farol/modules/task/desktop/settings"
	"github.com/legrch/farol/modules/task/domain/task"
	claude "github.com/legrch/farol/modules/task/infra/clients/claude"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/modules/task/infra/clients/filesystem"
	progress "github.com/legrch/farol/modules/task/infra/clients/provider"
	"github.com/legrch/farol/modules/task/infra/clients/signature"
	"github.com/legrch/farol/modules/task/infra/id"
	"github.com/legrch/farol/modules/task/infra/intent"
	"github.com/legrch/farol/modules/task/infra/lease"
	parentpeer "github.com/legrch/farol/modules/task/infra/peer/parent"
	processpeer "github.com/legrch/farol/modules/task/infra/peer/process"
	publicationpeer "github.com/legrch/farol/modules/task/infra/peer/publication"
	modelnative "github.com/legrch/farol/modules/task/infra/policy"
	registryrepo "github.com/legrch/farol/modules/task/infra/repos/registry"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
	"github.com/legrch/farol/modules/task/infra/scratch"
	settingsnative "github.com/legrch/farol/modules/task/infra/settings"
	workflowrt "github.com/legrch/farol/modules/task/infra/workflow"
	"github.com/legrch/farol/pkg/assembly"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
)

// TaskMethods is the Task half of the serve registry: model policy, model
// catalogue and the search for Codex. They need no native runtime, so a
// launch-less serve registers them too.
func TaskMethods() map[string]desktop.Method {
	decoder := modelnative.JSONDecoder{}
	service := modelapp.New(decoder, modelnative.SHA256Digester{}, []string{"codex"})
	methods := model.Methods(modelct.New(service), modelct.NewCatalogue(modelapp.NewCatalogue(service, decoder)))
	maps.Copy(methods, discover.Methods(codexDiscovery()))
	return methods
}

// codexDiscovery looks for Codex in this account's places.
func codexDiscovery() *discoverapp.Service {
	return discoverapp.New(discoverapp.Dependencies{Places: filesystem.Places(runtime.GOARCH), Files: filesystem.Executables{},
		Signatures: signature.New(), WithTimeout: context.WithTimeout})
}

// taskReaders answers in process what the settings writer asks of Task.
func taskReaders() (policydesktop.Tasks, policydesktop.Models) {
	policy := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	current := settingsct.New(settingsapp.New(settingsnative.JSONDecoder{}, settings.Policy(policy), settingsnative.JSONComparator{}))
	return policydesktop.Tasks{Compare: settings.Compared(current)}, policydesktop.Models{Resolve: model.Ready(modelct.New(policy))}
}

func newTaskCurrentSource() *sourcect.Contract {
	policy := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	return sourcect.New(sourceapp.New(settingsnative.JSONDecoder{}, taskpublication.Models(policy)))
}

// selectedRead is the launcher's read of one host over a published reader.
func selectedRead(hostID string, reader thread.Reader) *delegation.HostRead {
	return &delegation.HostRead{HostID: hostID, Reader: codexclient.SelectedPort(reader)}
}

// codexMethods is the selected Codex read of one connector slot, sealed to the
// current publication under the slot owner's gate; each socket operation takes
// its own read lease of the slot.
func (s *ComputerIngress) codexMethods(lifetime context.Context, slot *connectordesktop.Slot) (map[string]desktop.Method, *connectordomain.CodexRead) {
	parts := slot.Attachment()
	methods, selected := s.codexRead.Methods(lifetime, codexclient.PublishedOwner(parts.WithPublication, func() (*codexclient.AuthoritySnapshot, controlct.Reference, error) {
		return publicationpeer.Named(s.held(publication.HeldQuery{State: true, Known: true}).Known.Carried())
	}), parts.ReadLease)
	return methods, connectordesktop.SelectedRead(selected)
}

// publishedSelection is what one publication carries for Task, from the request's
// saved facts and Computer's projection of the approval published with them.
func (s *ComputerIngress) publishedSelection(ctx context.Context, in wire.ComputerAuthorityPublishRequest, approval authority.Approval) (any, error) {
	return publicationpeer.Carry(ctx, taskpublication.Joined(s.taskCurrentSource, s.peer.ProfileId), in.TaskCurrentSettings, approvalct.Project(approval))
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
	return delegation.New(delegation.Selected{Admission: runtime.Admission(), Control: runtime.Control(), Observation: runtime.Observation(), Scope: in.Route.Selection(), Binding: in.Binding, Parent: parent})
}

// NewClaudeHost is Task's deferred Claude host over one Computer execution. Nil
// reservations select the durable one of the turn's route. The issuer captures
// the SAME Task admission facade and Computer ceiling; production must supply
// qualified native preparation and a fresh route-specific recheck, and composes
// no host yet.
func NewClaudeHost(issuer *execution.Service, preparer processsvc.InvocationPreparer, reservations processsvc.Reservation, clock computerport.Clock,
	recheck func(context.Context, claude.Selection) (task.Capabilities, error), output func(context.Context, task.Reference, string) error) claude.NativeHost {
	return delegation.Host[claude.Selection, processsvc.Reservation]{Reservations: reservations, Durable: taskReservation, Prerequisites: []any{issuer, preparer, clock, recheck},
		Compose: func(selected claude.Selection, operation string, reservations processsvc.Reservation) (clientport.Provider, error) {
			return claude.NewProvider(claude.ProviderOptions{Selection: selected, OperationID: operation, Recheck: recheck, Output: output, Clock: clock.Now,
				Admit: processpeer.Admit(processct.NewAdmission(operation, issuer, preparer, reservations, clock, &sync.Mutex{}))})
		}}
}

// taskReservation is the durable launch reservation of the selected route.
func taskReservation(route repo.SelectedReservation) (processsvc.Reservation, error) {
	selected, err := reservationct.New(route)
	published, err := reservationpeer.New(selected, err, delegation.Refuse)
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
	gate     sync.Mutex
	closed   atomic.Bool
	peer     wire.Context
	owner    string
	chat     *ChatIngress
	journal  *taskrepo.Profile
	clients  *codexclient.ProfileClients
}

// OpenTaskProfile uses only the selected profile's already qualified fixed Task
// child. It never creates a missing profile child or restores active admissions.
// Physical storage qualification/exclusive old-writer handoff are separate gates.
func OpenTaskProfile(qualified *profile.Qualified, peer wire.Context, owner string, chat *ChatIngress) (*TaskProfile, error) {
	journal, err := delegation.OpenChild(delegation.Bound(peer, owner, chat), peer.ProfileId, qualified, taskrepo.OpenSelected)
	if err != nil {
		return nil, err
	}
	return newTaskProfile(peer, owner, chat, journal, journal.Close), nil
}

// Private seam only for labelled CPU journal boundaries. The public constructor
// always opens the qualified native repository above, once for the profile.
func newTaskProfile(peer wire.Context, owner string, chat *ChatIngress, journal repo.AdmissionJournal, closeJournal func() error) *TaskProfile {
	p := &TaskProfile{peer: peer, owner: owner, chat: chat, journal: &taskrepo.Profile{Journal: journal, Retire: closeJournal}, clients: codexclient.NativeProfileClients()}
	chats := parentpeer.Chats(func(handle string) (parentpeer.Turn, error) {
		h, err := p.chat.Get(handle)
		if err != nil {
			return parentpeer.Turn{}, err
		}
		return parentpeer.Turn{Binding: h.Binding, Admission: h.Conversation.Admission}, nil
	})
	p.lifetime = profilesvc.New(profilesvc.Dependencies{OwnerID: owner, ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration,
		Bound:   func() bool { return delegation.Bound(p.peer, p.owner, p.chat) },
		Journal: p.journal, Clients: p.clients, Chats: chats, Gate: &p.gate, Closed: &p.closed,
		Missing: delegation.Missing, Refuse: delegation.Refuse, Classify: delegation.RuntimeFailure})
	return p
}

// SelectCodex composes the selected turn's facade inside Task's selection. A
// turn is trusted Root selection, never a renderer or wire body.
func (p *TaskProfile) SelectCodex(ctx context.Context, turn capability.ProfileTurn) (*delegation.Ingress, error) {
	return delegation.Select(ctx, p != nil, p.service(), turn, func(route repo.SelectedJournal, client clientport.ProfileClient, authority peerport.Authority) (*delegation.Ingress, error) {
		return NewTaskIngress(delegation.Inputs{Route: taskrepo.ProfileRoute(route), Binding: turn.Selection.Binding(), Authority: authority, Delivery: turn.Delivery, Codex: codexclient.ProfileClient(client)}, controlct.Parent(turn.Parent))
	})
}

func (p *TaskProfile) service() *profilesvc.Service {
	return delegation.Held(p, func(p *TaskProfile) *profilesvc.Service { return p.lifetime })
}

// Available lets the delegation surface refuse a closed profile.
func (p *TaskProfile) Available(ctx context.Context) error {
	_, err := p.service().Available(ctx, profilesvc.AvailableQuery{})
	return err
}

// Close retires the Task lifetime; the outer profile owner stays open.
func (p *TaskProfile) Close(ctx context.Context) error {
	return delegation.Retire(ctx, p != nil, p.service())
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
	return delegation.NewSelector(surface, profile, profile.service(), &sync.Mutex{})
}

// taskPublication is Task's view of this root's publication; a missing root has
// none.
func (s *ComputerIngress) taskPublication() publicationpeer.Publication {
	return publicationpeer.New(delegation.Held(s, func(s *ComputerIngress) *publicationct.Contract { return s.published }), desktop.ValidID)
}

// PublishedCodexTurn names the publication a Task turn is selected over. Its
// origin is read from the publication, never supplied; the lifetime that receives
// the command compares it with its own. No production code selects a turn yet.
func (p *TaskProfile) PublishedCodexTurn(current *ComputerIngress, turn codexclient.PublishedTurn) profilesvc.PublishedCommand {
	published := current.taskPublication()
	return profilesvc.PublishedCommand{Origin: published.Origin(), Source: published.Turn(turn)}
}

// claimRead names the publication the lifetime's one read is claimed over.
func (p *TaskProfile) claimRead(current *ComputerIngress, read codexclient.ProfileRead) profilesvc.ClaimCommand {
	published := current.taskPublication()
	return profilesvc.ClaimCommand{Origin: published.Origin(), Source: published.Read(read)}
}

// newTaskReads joins the selected read to the lifetime open returns and to this
// publication, over the scratch of each selection.
func newTaskReads(current *ComputerIngress, read codexclient.ProfileRead, open func() (*TaskProfile, error)) *profilesvc.Reads {
	return &profilesvc.Reads{Published: current != nil, Port: codexclient.ClaimedPort,
		Open: func() (*profilesvc.Service, func(store.SelectedScratch) profilesvc.ClaimCommand, error) {
			p, err := open()
			return p.service(), func(root store.SelectedScratch) profilesvc.ClaimCommand { return p.claimRead(current, read.Over(root)) }, err
		}}
}

// taskArea wires the selected Codex read of this backend.
type taskArea struct {
	lifetime context.Context
	owned    *owners
	// read is the launch's selection; only a launch that made one asks for it.
	read delegation.ReadLaunch

	reads assembly.Once[*selection.Service]
}

// codexRead is the launcher's selected read. Native startup must separately
// qualify this source and the profile before exposing reads.
func (a *taskArea) codexRead() *selection.Service {
	return a.reads.Get(func() *selection.Service {
		qualified, chats := a.owned.profile, a.owned.conversations
		read := codexclient.ProfileRead{HostID: a.read.HostID, Verifier: codexclient.NativeBoundary(), Now: time.Now}
		return newCodexRead(a.lifetime, scratch.Selected{Resource: scratch.New(a.read.TrustedTemp)}, newTaskReads(a.owned.ingress, read, func() (*TaskProfile, error) {
			return OpenTaskProfile(qualified, chats.Peer(), chats.Owner(), chats)
		}))
	})
}

// liveTasks is the one owner of the live tasks of this run. It opens nothing
// until the host calls task.registry.open; a launch without a state directory
// gives it no repository, and that call is refused.
func (a *taskArea) liveTasks(state func(func(string) error) error, buildID string) (*registry.Service, error) {
	parts := registry.Dependencies{Clock: clock.System{}, IDs: id.Random{}, Log: log.Default(), Gate: &sync.Mutex{}}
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

func newCodexRead(ctx context.Context, directory store.SelectedDirectory, profiles capability.SelectedProfiles) *selection.Service {
	return selection.New(ctx, selection.Dependencies{Scratch: directory, Profiles: profiles, Gate: &sync.Mutex{}, AfterFunc: context.AfterFunc, WithTimeout: context.WithTimeout, Now: time.Now})
}

// ReadSelectedCodex exposes only IncludeResult. Selection remains sealed by the
// original TaskProfile reader, which rechecks exact current authority around IO.
// Only the explicitly selected, admitted connector registers the read method.
// The ordinary host-pipe registry and real launcher do not activate this source.
func (r *nativeRuntime) ReadSelectedCodex(ctx context.Context, request thread.Request) (*thread.Response, error) {
	return delegation.Current(r, func(r *nativeRuntime) (bool, *selection.Service) { return r.lifetime.Closed(), r.codexRead }).Read(ctx, request)
}

func (r *nativeRuntime) closeCodexRead() error {
	_, err := r.codexRead.Close(context.Background(), selection.CloseCommand{})
	return err
}

// taskLedger is the shared journal as the prepared task records its operation.
type taskLedger struct{ ledger *chatoperation.Service }

func (l taskLedger) Prepare(ctx context.Context, id string) error {
	_, err := l.ledger.Prepare(ctx, chatoperation.PrepareCommand{ID: id, Kind: operation.Attachment})
	return err
}

func (l taskLedger) Intent(ctx context.Context, id string) (bool, error) {
	got, err := l.ledger.Intent(ctx, chatoperation.IntentCommand{ID: id})
	if err != nil {
		return false, err
	}
	return got.Granted, nil
}

func (l taskLedger) Discard(ctx context.Context, id string) error {
	_, err := l.ledger.Discard(ctx, chatoperation.DiscardCommand{ID: id})
	return err
}

func (l taskLedger) Retain(ctx context.Context, id string, result operation.Result) (operation.Record, error) {
	got, err := l.ledger.Retain(ctx, chatoperation.RetainCommand{ID: id, Result: result})
	if err != nil {
		return operation.Record{}, err
	}
	return got.Record, nil
}

// taskSaved keeps the conversation that a finished task leaves.
type taskSaved struct{ saved *chatsaved.Service }

func (t taskSaved) Retain(ctx context.Context, id string, outcome conversation.Outcome, page client.Shown) (client.Known, error) {
	got, err := t.saved.Retain(ctx, chatsaved.RetainCommand{OperationID: id, Outcome: outcome, Routed: page.Routed, Address: page.Address})
	if err != nil {
		return client.Known{}, err
	}
	return got.Known, nil
}

// preparedTask is the one owner of the prepared ChatGPT task, with its private
// copies in the state directory. It touches nothing until the host asks; a
// launch without a state directory has none, and its calls are refused.
func preparedTask(state func(func(string) error) error, ledger *chatoperation.Service, saved *chatsaved.Service) (owned *chattask.Service, err error) {
	err = state(func(directory string) error {
		copies, err := stagingrepo.New(directory)
		if err != nil {
			return err
		}
		owned, err = chattask.New(chattask.Dependencies{Gate: gate.New(), Ledger: taskLedger{ledger}, Saved: taskSaved{saved}, Files: copies, Clock: turnclock.System{}, Log: log.Default()})
		return err
	})
	return owned, err
}

// preparedMethods are its methods.
func preparedMethods(prepared *chattask.Service) func() map[string]desktop.Method {
	return func() map[string]desktop.Method {
		return taskdesktop.Methods(prepared, taskdesktop.Mapping{Saved: savedwire.Told, Record: operationdesktop.Record})
	}
}
