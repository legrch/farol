// Package task_test holds what Task, Chat and Computer do together, over
// scripted journals, stores, browsers and providers.
//
// The product builds its root in boot/container from the storage of one
// profile. That root takes no double, so this file builds the same parts from
// the public constructors of their modules. The tests that check the wiring of
// the product's own root stay beside it in boot/container.
package task_test

import (
	"cmp"
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/legrch/farol/boot/container"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/modules/chat/infra/gate"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	computercapability "github.com/legrch/farol/modules/computer/app/ports/capability"
	computerpeer "github.com/legrch/farol/modules/computer/app/ports/peer"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	relaysvc "github.com/legrch/farol/modules/computer/app/services/relay"
	approvalct "github.com/legrch/farol/modules/computer/contracts/approval"
	publicationct "github.com/legrch/farol/modules/computer/contracts/publication"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	relaydesktop "github.com/legrch/farol/modules/computer/desktop/relay"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
	intentpeer "github.com/legrch/farol/modules/computer/infra/peer/intent"
	relaypeer "github.com/legrch/farol/modules/computer/infra/peer/relay"
	reservationpeer "github.com/legrch/farol/modules/computer/infra/peer/reservation"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	workspacerpc "github.com/legrch/farol/modules/computer/rpc/workspace"
	"github.com/legrch/farol/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/modules/task/app/ports/peer"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/app/ports/store"
	modelapp "github.com/legrch/farol/modules/task/app/services/policy"
	profilesvc "github.com/legrch/farol/modules/task/app/services/profile"
	"github.com/legrch/farol/modules/task/app/services/selection"
	sourceapp "github.com/legrch/farol/modules/task/app/services/source"
	"github.com/legrch/farol/modules/task/app/services/workflow"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	reservationct "github.com/legrch/farol/modules/task/contracts/reservation"
	sourcect "github.com/legrch/farol/modules/task/contracts/source"
	"github.com/legrch/farol/modules/task/contracts/thread"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	parentpeer "github.com/legrch/farol/modules/task/infra/peer/parent"
	publicationpeer "github.com/legrch/farol/modules/task/infra/peer/publication"
	modelnative "github.com/legrch/farol/modules/task/infra/policy"
	taskrepo "github.com/legrch/farol/modules/task/infra/repos/task"
	settingsnative "github.com/legrch/farol/modules/task/infra/settings"
	workflowrt "github.com/legrch/farol/modules/task/infra/workflow"
	systemclock "github.com/legrch/farol/pkg/clock"
	hostprofile "github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
	"github.com/legrch/netgex/rpc"
)

// ComputerIngress is one Computer root over the Store, files and clock a test
// gives it: the publication, the read intents, the claim set and the relay.
type ComputerIngress struct {
	effects            sync.Mutex
	approvalProjection sync.RWMutex
	mu                 sync.Mutex
	guard              struct{ mu sync.Mutex }

	root       *publication.Service
	published  *publicationct.Contract
	intents    *intentsvc.Service
	operations *operationsvc.Service
	route      *connectordesktop.Holder
	typed      connectordesktop.Typed

	store               accessrepo.Held
	native              computerstore.Workspace
	clock               computerport.Clock
	peer                wire.Context
	ownerID, computerID string
	taskCurrentSource   taskpublication.Resolver
}

// withClaims gives a literal root its services over its own gates.
func withClaims(root *ComputerIngress) *ComputerIngress {
	service, err := publication.New(root.publicationDependencies(&root.guard.mu))
	if err != nil {
		panic(err)
	}
	root.bind(service)
	root.typed, err = typedCalls()
	if err != nil {
		panic(err)
	}
	root.intents, err = intentsvc.New(intentsvc.Dependencies{Effects: &root.effects, State: &root.mu, Root: publication.Borrow(root.root), Claim: root.claim,
		Store: heldStore(root), Identity: root.publicationIdentity, Clock: accessrepo.Clock{}, Approvals: systemclock.System{},
		NewID: desktop.NewID, ValidID: desktop.ValidID, Unavailable: workspacect.StoreUnavailable, Issue: execution.Issue, Route: root.intentRoute})
	if err != nil {
		panic(err)
	}
	return root
}

// publicationDependencies is what the root's publication service runs over,
// with fence as its activation fence.
func (s *ComputerIngress) publicationDependencies(fence publication.Gate) publication.Dependencies {
	return publication.Dependencies{Effects: &s.effects, Projection: &s.approvalProjection, Fence: fence, State: &s.mu,
		Claims: s.claimSet, Store: heldStore(s), Codec: connectordesktop.Digest{}, Identity: s.publicationIdentity,
		Clock: s.publicationClock, Timers: systemclock.System{}, NewID: desktop.NewID, Unavailable: workspacect.StoreUnavailable,
		PublicationUnknown: settingsdesktop.PublicationUnknown}
}

func (s *ComputerIngress) bind(service *publication.Service) {
	s.root, s.published = service, publicationct.New(service)
	s.route = connectordesktop.NewHolder(&s.mu, publication.Borrow(service).Unknown)
}

// heldStore adapts the Store the root holds when it is used.
func heldStore(root *ComputerIngress) accessrepo.Publication {
	return accessrepo.NewPublication(func() accessrepo.Held { return root.store }, workspacect.StoreUnavailable)
}

func (s *ComputerIngress) claimSet(state publication.Gate, revoked func() bool) (publication.Claims, error) {
	var err error
	s.operations, err = operationsvc.New(operationsvc.Dependencies{Gate: state, Revoked: revoked, Valid: desktop.ValidID, Unavailable: workspacect.StoreUnavailable})
	return publication.ClaimFunc(s.claim), err
}

func (s *ComputerIngress) claim(operation string) error {
	_, err := s.operations.Claim(context.Background(), operationsvc.ClaimCommand{OperationID: operation})
	return err
}

func (s *ComputerIngress) publicationIdentity() computerrepo.PublicationIdentity {
	return computerrepo.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
}

func (s *ComputerIngress) publicationClock() computerport.Clock {
	return cmp.Or(s.clock, computerport.Clock(accessrepo.Clock{}))
}

func (s *ComputerIngress) refreshCurrentApproval(ctx context.Context) error {
	_, err := s.root.Refresh(ctx, publication.RefreshCommand{Attached: true})
	return err
}

func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	_, err := s.root.Freeze(ctx, publication.FreezeCommand{})
	return err
}

func (s *ComputerIngress) intentRoute(current computerpeer.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computercapability.IntentRoute, error) {
	route, err := connectordesktop.NewRoute(s.store, current, execution.Ceiling{Participant: participant, Approval: approval}, s.native, accessrepo.Clock{})
	if err != nil {
		return computercapability.IntentRoute{}, err
	}
	return computercapability.IntentRoute{Access: s.store, Issuer: execution.Borrow(route.Issuer), Clock: route.Clock, Install: func() { s.route.Install(route) }}, nil
}

func (s *ComputerIngress) relayRoute(current computerpeer.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computercapability.RelayRoute, error) {
	route, err := connectordesktop.NewRoute(s.store, current, execution.Ceiling{Participant: participant, Approval: approval}, s.native, s.publicationClock())
	if err != nil {
		return nil, err
	}
	return &relaydesktop.Route{Contract: route.Contract, Issuer: route.Issuer, Clock: route.Clock, Failure: connectordesktop.RouteFailure}, nil
}

func (s *ComputerIngress) relayOwner(turns computerpeer.RelayChat, mutations computercapability.RelayMutations) (*relaysvc.Service, error) {
	return relaysvc.New(relaysvc.Dependencies{Table: &sync.Mutex{}, Effects: &s.effects, State: &s.mu, Root: publication.Borrow(s.root),
		Claim: s.claim, Store: heldStore(s), Identity: s.publicationIdentity, Clock: s.publicationClock,
		Narrow: intentsvc.Policy, Same: reflect.DeepEqual, NewID: desktop.NewID, ValidID: desktop.ValidID, Unavailable: workspacect.StoreUnavailable,
		Invalid: relaydesktop.Invalid, Chat: turns, Routes: s.relayRoute, Mutations: mutations})
}

// Methods are the Computer calls of the admitted route.
func (s *ComputerIngress) Methods() map[string]desktop.Method {
	return connectordesktop.Selected(s.peer, s.typed, s.route.Selected)
}

func (s *ComputerIngress) publisher() settingsdesktop.Publisher {
	return settingsdesktop.Publisher{OwnerID: s.ownerID, ComputerID: s.computerID, Root: s.root, Select: s.publishedSelection}
}

func (s *ComputerIngress) publishedSelection(ctx context.Context, in wire.ComputerAuthorityPublishRequest, approval authority.Approval) (any, error) {
	return publicationpeer.Carry(ctx, taskpublication.Joined(s.taskCurrentSource, s.peer.ProfileId), in.TaskCurrentSettings, approvalct.Project(approval))
}

// Publish publishes the owner's approval at this root.
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
	return s.publisher().Publish(ctx, operation, in)
}

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*wire.ComputerAuthorityDeactivateResponse, error) {
	return s.publisher().Deactivate(ctx, operation)
}

// taskPublication is Task's view of this root's publication.
func (s *ComputerIngress) taskPublication() publicationpeer.Publication {
	return publicationpeer.New(delegation.Held(s, func(s *ComputerIngress) *publicationct.Contract { return s.published }), desktop.ValidID)
}

// typedCalls opens the calls of the typed Computer contract, as the product does.
func typedCalls() (connectordesktop.Typed, error) {
	server := connect.NewServer()
	workspacerpc.Register(server)
	opened, err := rpc.Bind(server, workspacerpc.OuterName,
		computerv1connect.WorkspaceServiceReadProcedure,
		computerv1connect.WorkspaceServiceListProcedure,
		computerv1connect.WorkspaceServiceSearchProcedure,
		computerv1connect.WorkspaceServiceCatalogueProcedure,
		computerv1connect.WorkspaceServiceBootstrapProcedure,
	)
	if err != nil {
		return connectordesktop.Typed{}, err
	}
	return connectordesktop.Typed{Read: workspacerpc.Read(opened), List: workspacerpc.List(opened), Search: workspacerpc.Search(opened),
		Catalogue: workspacerpc.Catalogue(opened), Bootstrap: workspacerpc.Bootstrap(opened),
		ReadAuthorization: workspacerpc.ReadAuthorization}, nil
}

func newTaskCurrentSource() *sourcect.Contract {
	policy := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	return sourcect.New(sourceapp.New(settingsnative.JSONDecoder{}, taskpublication.Models(policy)))
}

func intentChat(facade *conversation.Facade, retain intentpeer.Retain) *intentpeer.Chat {
	return intentpeer.New(facade, retain, func() conversation.AccountGate { return gate.New() })
}

// newChatComputerIngress joins one Chat ingress with a root: the root's read
// intents promote into that Chat's turns, and the relay serves them.
func newChatComputerIngress(chat *container.ChatIngress, computer *ComputerIngress, mutations computercapability.RelayMutations) (*relaydesktop.Adapter, error) {
	if err := connectordesktop.Owned(chat != nil, computer != nil); err != nil {
		return nil, err
	}
	host := relaydesktop.Host{Facade: chat.Facade() != nil, Peer: chat.Peer(), Owner: chat.Owner()}
	if err := host.Serves(computer.peer, computer.ownerID); err != nil {
		return nil, err
	}
	shared := intentChat(chat.Facade(), func(id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) (string, conversation.Binding) {
		h := chat.Retain(id, binding, live, beforeSend)
		return h.ID, h.Binding
	})
	if _, err := computer.intents.Share(context.Background(), intentsvc.ShareCommand{Chat: shared}); err != nil {
		return nil, err
	}
	turns := relaypeer.New(func(id string) (conversation.Binding, *conversation.Handle, error) {
		h, err := chat.Get(id)
		return h.Binding, h.Conversation, err
	}, workspacect.StoreUnavailable)
	owner, err := computer.relayOwner(turns, mutations)
	if err != nil {
		return nil, err
	}
	return relaydesktop.New(owner, chat.Peer()), nil
}

// NewChatComputerIngress is the join that can only read.
func NewChatComputerIngress(chat *container.ChatIngress, computer *ComputerIngress) (*relaydesktop.Adapter, error) {
	return newChatComputerIngress(chat, computer, computercapability.RelayMutations{})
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

// TaskProfile is one profile lifetime over the journal and clients a test gives
// it.
type TaskProfile struct {
	lifetime *profilesvc.Service
	gate     sync.Mutex
	closed   atomic.Bool
	peer     wire.Context
	owner    string
	chat     *container.ChatIngress
	journal  *taskrepo.Profile
	clients  *codexclient.ProfileClients
}

func newTaskProfile(peer wire.Context, owner string, chat *container.ChatIngress, journal repo.AdmissionJournal, closeJournal func() error, clients *codexclient.ProfileClients) *TaskProfile {
	p := &TaskProfile{peer: peer, owner: owner, chat: chat, journal: &taskrepo.Profile{Journal: journal, Retire: closeJournal}, clients: clients}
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

// openTaskProfile is that lifetime over the journal in the profile's own Task
// folder.
func openTaskProfile(qualified *hostprofile.Qualified, peer wire.Context, owner string, chat *container.ChatIngress, clients *codexclient.ProfileClients) (*TaskProfile, error) {
	journal, err := delegation.OpenChild(delegation.Bound(peer, owner, chat), peer.ProfileId, qualified, taskrepo.OpenSelected)
	if err != nil {
		return nil, err
	}
	return newTaskProfile(peer, owner, chat, journal, journal.Close, clients), nil
}

func (p *TaskProfile) service() *profilesvc.Service {
	return delegation.Held(p, func(p *TaskProfile) *profilesvc.Service { return p.lifetime })
}

// SelectCodex opens the ingress of one selected turn.
func (p *TaskProfile) SelectCodex(ctx context.Context, turn capability.ProfileTurn) (*delegation.Ingress, error) {
	return delegation.Select(ctx, p != nil, p.service(), turn, func(route repo.SelectedJournal, client clientport.ProfileClient, authority peerport.Authority) (*delegation.Ingress, error) {
		return container.NewTaskIngress(delegation.Inputs{Route: taskrepo.ProfileRoute(route), Binding: turn.Selection.Binding(), Authority: authority, Delivery: turn.Delivery, Codex: delegation.ChatCodex(codexclient.ProfileClient(client))}, controlct.Parent(turn.Parent))
	})
}

// Available refuses a closed profile.
func (p *TaskProfile) Available(ctx context.Context) error {
	_, err := p.service().Available(ctx, profilesvc.AvailableQuery{})
	return err
}

// Close retires the lifetime.
func (p *TaskProfile) Close(ctx context.Context) error {
	return delegation.Retire(ctx, p != nil, p.service())
}

// NewWorkflow captures a workflow over turns this profile already selected.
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

// NewTaskSelector joins Task's selector to a surface over the same profile.
func NewTaskSelector(surface *delegation.Surface[capability.ProfileTurn], profile *TaskProfile) (*profilesvc.Selector, error) {
	return delegation.NewSelector(surface, profile, profile.service(), &sync.Mutex{})
}

// PublishedCodexTurn names the publication a Task turn is selected over.
func (p *TaskProfile) PublishedCodexTurn(current *ComputerIngress, turn codexclient.PublishedTurn) profilesvc.PublishedCommand {
	published := current.taskPublication()
	return profilesvc.PublishedCommand{Origin: published.Origin(), Source: published.Turn(turn)}
}

// claimRead names the publication the lifetime's one read is claimed over.
func (p *TaskProfile) claimRead(current *ComputerIngress, read codexclient.ProfileRead) profilesvc.ClaimCommand {
	published := current.taskPublication()
	return profilesvc.ClaimCommand{Origin: published.Origin(), Source: published.Read(read)}
}

// newTaskReads joins the selected read to the lifetime that open returns.
func newTaskReads(current *ComputerIngress, read codexclient.ProfileRead, open func() (*TaskProfile, error)) *profilesvc.Reads {
	return &profilesvc.Reads{Published: current != nil, Port: codexclient.ClaimedPort,
		Open: func() (*profilesvc.Service, func(store.SelectedScratch) profilesvc.ClaimCommand, error) {
			p, err := open()
			return p.service(), func(root store.SelectedScratch) profilesvc.ClaimCommand { return p.claimRead(current, read.Over(root)) }, err
		}}
}

// codexReads is the selected Codex read as one backend holds it.
type codexReads struct{ read *selection.Service }

func newCodexReads(ctx context.Context, directory store.SelectedDirectory, profiles capability.SelectedProfiles) *codexReads {
	return &codexReads{read: selection.New(ctx, selection.Dependencies{Scratch: directory, Profiles: profiles, Gate: &sync.Mutex{},
		AfterFunc: context.AfterFunc, WithTimeout: context.WithTimeout, Now: time.Now})}
}

// ReadSelectedCodex asks the selected read.
func (r *codexReads) ReadSelectedCodex(ctx context.Context, request thread.Request) (*thread.Response, error) {
	return delegation.Current(r, func(r *codexReads) (bool, *selection.Service) { return false, r.read }).Read(ctx, request)
}

func (r *codexReads) closeCodexRead() error {
	_, err := r.read.Close(context.Background(), selection.CloseCommand{})
	return err
}
