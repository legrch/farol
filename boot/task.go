package boot

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	approvalct "github.com/legrch/farol/modules/computer/contracts/approval"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	reservationpeer "github.com/legrch/farol/modules/computer/infra/peer/reservation"
	"github.com/legrch/farol/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/modules/task/app/ports/peer"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/app/ports/store"
	modelapp "github.com/legrch/farol/modules/task/app/services/policy"
	profilesvc "github.com/legrch/farol/modules/task/app/services/profile"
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
	"github.com/legrch/farol/modules/task/desktop/model"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	"github.com/legrch/farol/modules/task/desktop/settings"
	"github.com/legrch/farol/modules/task/domain/task"
	claude "github.com/legrch/farol/modules/task/infra/clients/claude"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	progress "github.com/legrch/farol/modules/task/infra/clients/provider"
	"github.com/legrch/farol/modules/task/infra/intent"
	approvalpeer "github.com/legrch/farol/modules/task/infra/peer/approval"
	parentpeer "github.com/legrch/farol/modules/task/infra/peer/parent"
	processpeer "github.com/legrch/farol/modules/task/infra/peer/process"
	modelnative "github.com/legrch/farol/modules/task/infra/policy"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
	"github.com/legrch/farol/modules/task/infra/scratch"
	settingsnative "github.com/legrch/farol/modules/task/infra/settings"
	workflowrt "github.com/legrch/farol/modules/task/infra/workflow"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
)

// taskMethods is the Task half of the serve registry: model policy, model
// catalogue and current settings. They need no native runtime, so a launch-less
// serve registers them too. Any shared name refuses the whole registry.
func taskMethods() (map[string]desktop.Method, error) {
	decoder := modelnative.JSONDecoder{}
	service := modelapp.New(decoder, modelnative.SHA256Digester{}, []string{"codex"})
	current := settingsct.New(settingsapp.New(settingsnative.JSONDecoder{}, settings.Policy(service)))
	methods, err := desktop.Merge(model.Methods(modelct.New(service), modelct.NewCatalogue(modelapp.NewCatalogue(service, decoder))), settings.Methods(current))
	if err != nil {
		return nil, errors.New("task_method_conflict")
	}
	return methods, nil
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
		carried := taskpublication.Carried[codexclient.AuthoritySnapshot](s.held(publication.HeldQuery{State: true, Known: true}).Known.Carried())
		ref, err := taskpublication.Reference(carried.Read)
		return carried.Codex, ref, err
	}), parts.ReadLease)
	return methods, connectordesktop.SelectedRead(selected)
}

// publishedSelection is the Task selection one publication carries: the current
// source joined with the grant of the same approval. The value spans Task and
// Computer, so it is mapped here.
func (s *ComputerIngress) publishedSelection(ctx context.Context, in wire.ComputerAuthorityPublishRequest, approval authority.Approval) (any, error) {
	source, read, err := taskpublication.Derive(ctx, s.taskCurrentSource, in.TaskCurrentSettings)
	if err != nil {
		return nil, err
	}
	joined, currentTaskRead, err := taskpublication.Join(ctx, source, read, s.peer.ProfileId, publishedGrant(approval))
	if err != nil {
		return nil, err
	}
	return &taskpublication.Selection[codexclient.AuthoritySnapshot]{Codex: codexclient.Published(joined), Read: currentTaskRead}, nil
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
	return processct.NewReservation(published), nil
}

// publishedGrant is the grant a Task source is joined with, out of the approval
// of the same publication.
func publishedGrant(approval authority.Approval) peerport.TaskGrant {
	return approvalpeer.Grant(approvalct.Project(approval))
}

// currentCodexPublication reads both projections of this root's publication in
// one visit for Task.
func (s *ComputerIngress) currentCodexPublication(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, *wire.TaskCodexReadSelection, error) {
	return taskpublication.Current(ctx, s != nil, hostID, scratch, func(inspect func(taskpublication.Found[codexclient.AuthoritySnapshot]) error) error {
		return s.withCurrent(func(held publication.Current) error {
			selected := taskpublication.Carried[codexclient.AuthoritySnapshot](held.Known.Carried())
			fence, published := held.Known.Fence()
			return inspect(taskpublication.Found[codexclient.AuthoritySnapshot]{Snapshot: selected.Codex, Read: selected.Read,
				Visit: taskpublication.Visit{Unknown: held.Unknown, Exhausted: held.Exhausted, Published: published, Fence: fence, Revision: held.Revision}})
		})
	})
}

// currentCodexReadAuthority returns only the exact pair in the same guarded
// publication as the snapshot. This metadata does not prove native/provider
// membership or authority and activates no external read route.
func (s *ComputerIngress) currentCodexReadAuthority(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, controlct.Reference, error) {
	a, read, err := s.currentCodexPublication(ctx, hostID, scratch)
	if err != nil {
		return codexclient.AuthoritySnapshot{}, controlct.Reference{}, err
	}
	ref, err := taskpublication.Reference(read)
	if err != nil {
		return codexclient.AuthoritySnapshot{}, controlct.Reference{}, err
	}
	return a, ref, nil
}

// TaskProfile joins one backend's trusted values to Task's profile lifetime,
// which owns the journal owners, the original clients, the dispatch recheck and
// close. NativeRuntime must not expose it until trusted selection is connected.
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
	p.lifetime = profilesvc.New(profilesvc.Dependencies{OwnerID: owner, ProfileID: peer.ProfileId,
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
// production code calls it, and NativeRuntime neither exposes nor activates it.
func (p *TaskProfile) NewWorkflow(ctx context.Context, in profilesvc.CaptureCommand) (*profilesvc.Workflow, error) {
	return profilesvc.CaptureWorkflow(ctx, p.service(), profilesvc.WorkflowDependencies{
		Chats: parentpeer.Entries(func(handle string) (parentpeer.Entry, error) {
			h, err := p.chat.Get(handle)
			return parentpeer.Entry{ID: h.ID, Binding: h.Binding, Conversation: h.Conversation}, err
		}),
		Stores:   func() (repo.WorkflowStore, bool) { return workflowrt.Held(p.journal) },
		Controls: workflowrt.Controls{},
		Runners:  workflowrt.Runners(workflow.NewEngine),
	}, in)
}

// NewTaskSelector joins Task's selector to a surface composed over the same
// profile. No production code calls it yet.
func NewTaskSelector(surface *delegation.Surface[capability.ProfileTurn], profile *TaskProfile) (*profilesvc.Selector, error) {
	return delegation.NewSelector(surface, profile, profile.service(), &sync.Mutex{})
}

// publishes reports that a publication belongs to this backend and owner.
func (p *TaskProfile) publishes(s *ComputerIngress) bool {
	return p != nil && s != nil && s.peer == p.peer && s.ownerID == p.owner
}

// PublishedCodexTurn names the publication a Task turn is selected over. Whether
// it belongs to this backend and owner is derived here, never supplied. No
// production code selects a turn yet.
func (p *TaskProfile) PublishedCodexTurn(current *ComputerIngress, turn codexclient.PublishedTurn) profilesvc.PublishedCommand {
	turn.Current = func(ctx context.Context, hostID, scratch string) (codexclient.AuthoritySnapshot, error) {
		snapshot, _, err := current.currentCodexPublication(ctx, hostID, scratch)
		return snapshot, err
	}
	return profilesvc.PublishedCommand{Published: p.publishes(current), Source: turn}
}

// claimRead names the publication the lifetime's one read is claimed over. The
// publication is a prerequisite, not native qualification.
func (p *TaskProfile) claimRead(current *ComputerIngress, read codexclient.ProfileRead) profilesvc.ClaimCommand {
	read.Source, read.Current = current, current.currentCodexReadAuthority
	return profilesvc.ClaimCommand{Published: p.publishes(current), Source: read}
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

// composeCodexRead composes the selected read and offers it to the root's
// connector, when the launch selected one.
func (r *NativeRuntime) composeCodexRead(lifetime context.Context, selected *delegation.ReadLaunch) {
	selected.Compose(func(read delegation.ReadLaunch) {
		r.selectNativeCodexRead(lifetime, read)
		r.ingress.codexRead = selectedRead(read.HostID, thread.ReaderFunc(r.ReadSelectedCodex))
	})
}

// selectNativeCodexRead composes the launcher's selected read. Native startup
// must separately qualify this source and the profile before exposing reads.
func (r *NativeRuntime) selectNativeCodexRead(ctx context.Context, input delegation.ReadLaunch) {
	read := codexclient.ProfileRead{HostID: input.HostID, Verifier: codexclient.NativeBoundary(), Now: time.Now}
	r.codexRead = newCodexRead(ctx, scratch.Selected{Resource: scratch.New(input.TrustedTemp)}, newTaskReads(r.ingress, read, func() (*TaskProfile, error) {
		return OpenTaskProfile(r.profile, r.conversations.Peer(), r.conversations.Owner(), r.conversations)
	}))
}

func newCodexRead(ctx context.Context, directory store.SelectedDirectory, profiles capability.SelectedProfiles) *selection.Service {
	return selection.New(ctx, selection.Dependencies{Scratch: directory, Profiles: profiles, Gate: &sync.Mutex{}, AfterFunc: context.AfterFunc, WithTimeout: context.WithTimeout, Now: time.Now})
}

// ReadSelectedCodex exposes only IncludeResult. Selection remains sealed by the
// original TaskProfile reader, which rechecks exact current authority around IO.
// Only the explicitly selected, admitted connector registers the read method.
// The ordinary host-pipe registry and real launcher do not activate this source.
func (r *NativeRuntime) ReadSelectedCodex(ctx context.Context, request thread.Request) (*thread.Response, error) {
	return delegation.Current(r, func(r *NativeRuntime) (bool, *selection.Service) { return r.lifetime.Closed(), r.codexRead }).Read(ctx, request)
}

func (r *NativeRuntime) closeCodexRead() error {
	_, err := r.codexRead.Close(context.Background(), selection.CloseCommand{})
	return err
}
