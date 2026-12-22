package boot

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	chatct "github.com/legrch/farol/modules/chat/contracts/admission"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	turndesktop "github.com/legrch/farol/modules/chat/desktop/turn"
	"github.com/legrch/farol/modules/chat/infra/gate"
	chatintent "github.com/legrch/farol/modules/chat/infra/intent"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	continuitysvc "github.com/legrch/farol/modules/computer/app/services/continuity"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	relaysvc "github.com/legrch/farol/modules/computer/app/services/relay"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	browsect "github.com/legrch/farol/modules/computer/contracts/browse"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/desktop/check"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/desktop/continuity"
	intentdesktop "github.com/legrch/farol/modules/computer/desktop/intent"
	relaydesktop "github.com/legrch/farol/modules/computer/desktop/relay"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/desktop/stop"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	admissionpeer "github.com/legrch/farol/modules/computer/infra/peer/admission"
	intentpeer "github.com/legrch/farol/modules/computer/infra/peer/intent"
	relaypeer "github.com/legrch/farol/modules/computer/infra/peer/relay"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	selftestinfra "github.com/legrch/farol/modules/computer/infra/selftest"
	taskct "github.com/legrch/farol/modules/task/contracts/admission"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// ComputerIngress belongs to trusted root composition. It never restores live
// membership from history, an operation body or approval. Publication and actual
// Chat admission are separate one-shot effects. The first slice admits only fresh
// ordinary list/read intents; it performs no browser/provider dispatch.
//
// The root's four locks are constructed once here and injected into the
// publication service, which owns the fence, the uncertainty, the retirement,
// the publication record and the attached renewal they guard (see its lock
// order). The read intent service takes the same instances for the previews and
// consumed Task and Turn IDs; boot borrows them for the route it still keeps.
type ComputerIngress struct {
	effects            sync.Mutex   // serializes publication/admission IO, never current guards
	approvalProjection sync.RWMutex // joins acknowledged time-only Store changes with Settings
	mu                 sync.Mutex   // root state; the claim set's gate
	guard              struct {
		mu sync.Mutex // the activation fence
	}
	root *publication.Service
	// The interface keeps the root joins testable at the native storage
	// boundary. Public construction still takes the concrete qualified Store;
	// it cannot select a weaker authority owner.
	store               accessrepo.Held
	stopOwner           *connectorsvc.OriginalStopOwner
	checkOwner          *connectorsvc.ConnectionCheckOwner
	continuityOwner     *continuitysvc.Service
	intents             *intentsvc.Service // read intents over the root's gates
	native              computerport.Workspace
	clock               computerport.Clock
	peer                wire.Context
	ownerID, computerID string
	operations          *operationsvc.Service // claim set of this lifetime over mu
	route               *connectordesktop.Route
	taskCurrentSource   taskpublication.Resolver
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *settingsdesktop.Owner
	processes computerport.ShellSelection
}

// ComputerForChat takes the actual admitted handle's published facade and the
// already qualified native state owner. The immutable seal comes from its
// original admission, never decoded startup metadata or request correlation.
func ComputerForChat(store *accessrepo.Store, current *chatct.Current, seal execution.Ceiling, native *filesystem.Workspace) (*connectordesktop.Route, error) {
	if err := connectordesktop.Owned(store != nil, current != nil, native != nil); err != nil {
		return nil, err
	}
	peer, err := admissionpeer.NewChat(current)
	if err != nil {
		return nil, connectordesktop.RouteFailure(err)
	}
	return connectordesktop.NewRoute(store, peer, seal, native, accessrepo.Clock{})
}

// ComputerForTask selects the exact delegated task facade once, independently
// of every desktop request. Boot keeps this route for that owner's lifetime.
func ComputerForTask(store *accessrepo.Store, current *taskct.Contract, seal execution.Ceiling, native *filesystem.Workspace) (*connectordesktop.Route, error) {
	if err := connectordesktop.Owned(store != nil, current != nil, native != nil); err != nil {
		return nil, err
	}
	peer, err := admissionpeer.NewTask(current)
	if err != nil {
		return nil, connectordesktop.RouteFailure(err)
	}
	return connectordesktop.NewRoute(store, peer, seal, native, accessrepo.Clock{})
}

// newComputerIngress composes one backend's root and attaches its Chat. Owner
// Settings queries use a real current publication, independently of that Chat
// membership.
func newComputerIngress(store *accessrepo.Store, chat *chatlifecycle.Service, native computerport.Workspace, peer wire.Context, ownerID, computerID string) (*ComputerIngress, error) {
	if err := settingsdesktop.Composable(peer, ownerID, computerID, store != nil, chat != nil, native != nil); err != nil {
		return nil, err
	}
	continuityOwner, err := continuitysvc.New(store)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	s := &ComputerIngress{store: store, continuityOwner: continuityOwner, native: native, peer: peer, ownerID: ownerID, computerID: computerID}
	s.root, err = computerRoot(s)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	s.intents, err = computerIntents(s)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	s.taskCurrentSource = newTaskCurrentSource()
	_, err = s.intents.Attach(context.Background(), intentsvc.AttachCommand{Chat: intentChat(conversation.New(chat), nil)})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// computerRoot builds the root's publication service over the root's lock
// instances. Its claim set is the root's one claim set, gated by the root
// state lock, so a poison and a claim stay one serialized decision. The
// Store, identity and clock are read from the root when used.
func computerRoot(root *ComputerIngress) (*publication.Service, error) {
	return publication.New(publication.Dependencies{Effects: &root.effects, Projection: &root.approvalProjection, Fence: &root.guard.mu, State: &root.mu,
		Claims: root.claimSet, Store: heldStore(root), Codec: connectordesktop.Digest{}, Identity: root.publicationIdentity,
		Clock: root.publicationClock, Timers: systemclock.System{}, NewID: desktop.NewID, Unavailable: workspacect.StoreUnavailable,
		PublicationUnknown: settingsdesktop.PublicationUnknown})
}

// heldStore adapts the Store the root holds when it is used.
func heldStore(root *ComputerIngress) accessrepo.Publication {
	return accessrepo.NewPublication(func() accessrepo.Held { return root.store }, workspacect.StoreUnavailable)
}

// claimSet builds the root's one claim set over the service's state gate.
func (s *ComputerIngress) claimSet(state publication.Gate, revoked func() bool) (publication.Claims, error) {
	var err error
	s.operations, err = operationsvc.New(operationsvc.Dependencies{Gate: state, Revoked: revoked, Valid: desktop.ValidID, Unavailable: workspacect.StoreUnavailable})
	return publication.ClaimFunc(s.claim), err
}

// The claim set records every consumed operation ID for this backend lifetime.
// Nothing is evicted and no count refuses a claim: an ID stays claimed until the
// process exits, so a late or lost reply can never mint replacement work. Each
// entry is a fixed-size digest plus one state byte. A durable operation-ID
// record is deferred; a restart empties the set exactly as before. Connector
// Close, read-intent withdrawal and authority Deactivate claim like any other
// call: with no capacity to reach they need no reserve.
func (s *ComputerIngress) claim(operation string) error {
	_, err := s.operations.Claim(context.Background(), operationsvc.ClaimCommand{OperationID: operation})
	return err
}

// publicationIdentity is the root identity a publication belongs to.
func (s *ComputerIngress) publicationIdentity() computerport.PublicationIdentity {
	return computerport.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
}

// publicationClock is the root's clock, or the Store's when none was
// selected.
func (s *ComputerIngress) publicationClock() computerport.Clock {
	return cmp.Or(s.clock, computerport.Clock(accessrepo.Clock{}))
}

// held reads the root state under the gates the caller holds (see
// publication.HeldResult).
func (s *ComputerIngress) held(q publication.HeldQuery) publication.HeldResult {
	out, err := s.root.Held(context.Background(), q)
	if err != nil {
		return publication.HeldResult{}
	}
	return *out
}

// withCurrent runs inspect over the current root state under guard.mu, then
// mu.
func (s *ComputerIngress) withCurrent(inspect func(publication.Current) error) error {
	_, err := s.root.WithCurrent(context.Background(), publication.WithCurrentQuery{Inspect: inspect})
	return err
}

// refreshCurrentApproval refreshes the attached renewal, or the owner's own
// publication when none is attached.
func (s *ComputerIngress) refreshCurrentApproval(ctx context.Context) error {
	_, err := s.root.Refresh(ctx, publication.RefreshCommand{Attached: true})
	return err
}

// freezeForRetirement joins the original publication/admission work under
// its existing effects gate. Closure is permanent even if withdrawal or later
// capture fails.
func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	if err := connectordesktop.Owned(s != nil); err != nil {
		return err
	}
	_, err := s.root.Freeze(ctx, publication.FreezeCommand{})
	return err
}

// settings is the Settings authority over the parts the root holds now.
func (s *ComputerIngress) settings() settingsdesktop.Source {
	_, approvals := s.store.(accessrepo.OwnerApprovals)
	return settingsdesktop.Source{Root: s.root, Approvals: approvals, Native: s.native, Clock: s.publicationClock}
}

func (s *ComputerIngress) settingsAuthority(ctx context.Context, requested wire.ComputerAuthorityPublication) (*publication.Lease, error) {
	return s.settings().Authority(ctx, requested)
}

// settingsReads is the desktop route of the four owner Settings reads.
func (s *ComputerIngress) settingsReads() settingsdesktop.Browse {
	return settingsdesktop.Browse{Ready: s.native != nil, Refresh: s.refreshCurrentApproval,
		Select: func(ctx context.Context, requested wire.ComputerAuthorityPublication) (*browsect.Contract, error) {
			return s.settings().Contract(ctx, requested)
		}}
}

func (s *ComputerIngress) publisher() settingsdesktop.Publisher {
	return settingsdesktop.Publisher{OwnerID: s.ownerID, ComputerID: s.computerID, Root: s.root, Select: s.publishedSelection}
}

// Publish publishes the owner's approval at this root.
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
	return s.publisher().Publish(ctx, operation, in)
}

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*wire.ComputerAuthorityDeactivateResponse, error) {
	return s.publisher().Deactivate(ctx, operation)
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
	return &taskSelection{codex: codexclient.Published(joined), read: currentTaskRead}, nil
}

// computerIntents builds the root's read intent owner over the root's own
// effects and state gates, publication service, claim set and Store.
func computerIntents(root *ComputerIngress) (*intentsvc.Service, error) {
	return intentsvc.New(intentsvc.Dependencies{Effects: &root.effects, State: &root.mu, Root: publication.Borrow(root.root), Claim: root.claim,
		Store: heldStore(root), Identity: root.publicationIdentity, Clock: accessrepo.Clock{}, Approvals: browserClock{},
		NewID: desktop.NewID, ValidID: desktop.ValidID, Unavailable: workspacect.StoreUnavailable, Issue: execution.Issue, Route: root.intentRoute})
}

// intentRoute selects the native route of one admission; Install publishes it
// inside the admission's commit.
func (s *ComputerIngress) intentRoute(current computerport.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computerport.IntentRoute, error) {
	route, err := connectordesktop.NewRoute(s.store, current, execution.Ceiling{Participant: participant, Approval: approval}, s.native, accessrepo.Clock{})
	if err != nil {
		return computerport.IntentRoute{}, err
	}
	return computerport.IntentRoute{Access: s.store, Issuer: execution.Borrow(route.Issuer), Clock: route.Clock, Install: func() { s.route = route }}, nil
}

// relayRoute selects the native route of one Chat attachment.
func (s *ComputerIngress) relayRoute(current computerport.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computerport.RelayRoute, error) {
	route, err := connectordesktop.NewRoute(s.store, current, execution.Ceiling{Participant: participant, Approval: approval}, s.native, s.publicationClock())
	if err != nil {
		return nil, err
	}
	return &relaydesktop.Route{Contract: route.Contract, Issuer: route.Issuer, Clock: route.Clock, Failure: connectordesktop.RouteFailure}, nil
}

func intentChat(facade *conversation.Facade, retain intentpeer.Retain) *intentpeer.Chat {
	return intentpeer.New(facade, retain, func() conversation.AccountGate { return gate.New() })
}

// shareChat installs the one Chat facade and turn registry the read intents
// promote into, before the first admission.
func (s *ComputerIngress) shareChat(chat *ChatIngress) error {
	_, err := s.intents.Share(context.Background(), intentsvc.ShareCommand{Chat: intentChat(chat.Facade(), func(id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) (string, conversation.Binding) {
		h := chat.Retain(id, binding, live, beforeSend)
		return h.ID, h.Binding
	})})
	return err
}

func intentCatalogue(policy wire.ChatModelPolicy, profiles []wire.ChatBrowserModelProfile) (computerport.IntentCatalogue, error) {
	return intentpeer.Catalogue(conversation.NewModelCatalogues(chatintent.SHA256{}).Read(turndesktop.ModelPolicy(policy, profiles)))
}

func (s *ComputerIngress) intentDesktop() *intentdesktop.Adapter {
	return intentdesktop.ForOwner(s.intents, connectordesktop.PublicationFromWire, intentCatalogue)
}

func (s *ComputerIngress) selectedRoute() (*connectordesktop.Route, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connectordesktop.Usable(s.held(publication.HeldQuery{State: true}).Unknown, s.route)
}

// settingsMutations composes the Settings mutation owner of this root over a
// qualified exclusive journal/native owner.
func settingsMutations(computer *ComputerIngress, writes computerport.RelayMutations) (*settingsdesktop.Owner, error) {
	if err := connectordesktop.Owned(computer != nil); err != nil {
		return nil, err
	}
	return settingsdesktop.NewOwner(settingsdesktop.OwnerDependencies{Root: computer, Identity: computer.publicationIdentity, Renew: computer.refreshCurrentApproval,
		Authority: func(ctx context.Context, publication wire.ComputerAuthorityPublication) (computerport.CurrentOwnerApproval, error) {
			return computer.settingsAuthority(ctx, publication)
		},
		Clock: func() computerport.Clock { return computer.clock }, Fallback: accessrepo.Clock{},
		Claim: computer.claim, Claims: computer.operations, Writes: writes})
}

// selfTest is the self-test over the slots of connector. Everything is read
// from the root when called.
func (s *ComputerIngress) selfTest(connector *connectordesktop.Connector) selftestdesktop.Join[*connectordesktop.Slot, connectordesktop.SlotPort] {
	return selftestdesktop.Join[*connectordesktop.Slot, connectordesktop.SlotPort]{Sessions: connector.Service, Host: connector, Root: &selftestdesktop.Root[*connectordesktop.Slot]{
		Owner:  func() selftestdesktop.Owner { return selftestdesktop.Owner(s.mutations.Scratch()) },
		Joined: func() bool { return s.mutations.Joined(s) },
		Identity: func() selftestsvc.Owner {
			return selftestsvc.Owner{OwnerID: s.ownerID, ProfileID: s.peer.ProfileId, ComputerID: s.computerID}
		},
		Launch: func() computerport.ShellSelection { return connectordesktop.SelectShell(s.processes) },
		Route:  selfTestRoute,
		Bridge: selftestdesktop.Bridge{Failure: selftestinfra.Failure, FileRequest: selftestinfra.FileRequest, Outcome: selftestinfra.Outcome,
			Checks: func(w selftestdesktop.Workspace) selftestdesktop.Checker { return selftestinfra.Workspace(w) },
			Shell: func(config selftestdesktop.ShellConfig) selftestdesktop.Process {
				return selftestinfra.NewShell(selftestinfra.ShellConfig(config))
			}}}}
}

// selfTestRoute is the slot's route as it is now.
func selfTestRoute(slot *connectordesktop.Slot) selftestdesktop.Route {
	return selftestdesktop.RouteOver(slot.Attachment().Route.Workspace, func() *connectordesktop.Route { return slot.Attachment().Route })
}

// ownerMethods is the closed owner-publication and Settings-read surface.
// It creates no Chat, mutation, process, connector or Task capability.
func (s *ComputerIngress) ownerMethods() map[string]desktop.Method {
	methods := s.settingsReads().Methods()
	maps.Copy(methods, continuity.ForOwner(s.continuityOwner).Methods())
	maps.Copy(methods, settingsdesktop.Authority{OwnerID: s.ownerID, ComputerID: s.computerID, Deactivate: s.Deactivate, Publish: s.Publish}.Methods())
	return methods
}

// Methods registers everything once before Server.New copies the registry. The
// holder selects only a route minted by this root's known publication+actual
// admission; body IDs and the presence of a registered read capability create no
// authority.
func (s *ComputerIngress) Methods() map[string]desktop.Method {
	methods := s.ownerMethods()
	maps.Copy(methods, stop.ForOwner(s.stopOwner).Methods())
	maps.Copy(methods, check.ForOwner(s.checkOwner).Methods())
	maps.Copy(methods, connectordesktop.Selected(s.peer, s.selectedRoute))
	maps.Copy(methods, s.intentDesktop().Methods())
	return methods
}

// NewChatComputerIngress serves the one existing Chat/Computer join to the Chat
// host. The join owns neither an executor nor a queue.
func NewChatComputerIngress(chat *ChatIngress, computer *ComputerIngress) (*relaydesktop.Adapter, error) {
	return newChatComputerIngress(chat, computer, computerport.RelayMutations{})
}

// NewChatComputerMutationIngress binds already qualified concrete owners. It
// does not open/create storage, migrate an old TS writer, or add write approval.
// Runtime activation requires the exclusive handoff independently of this join.
func NewChatComputerMutationIngress(chat *ChatIngress, computer *ComputerIngress, journal *mutationrepo.Repository, native *filesystem.Mutable) (*relaydesktop.Adapter, error) {
	if err := connectordesktop.Owned(journal != nil, native != nil); err != nil {
		return nil, err
	}
	return chatComputerMutationIngress(chat, computer, computerport.RelayMutations{Repository: journal, Native: native, Digester: filesystem.Digester{}})
}

// The write owners are existing Computer ports selected by trusted Root. Neither
// a relay request nor a Task process reservation can select them.
func chatComputerMutationIngress(chat *ChatIngress, computer *ComputerIngress, owners computerport.RelayMutations) (*relaydesktop.Adapter, error) {
	if err := relaydesktop.Qualified(owners); err != nil {
		return nil, err
	}
	return newChatComputerIngress(chat, computer, owners)
}

// newChatComputerIngress builds the relay over the Chat turn registry and
// serves it to the Chat host.
func newChatComputerIngress(chat *ChatIngress, computer *ComputerIngress, mutations computerport.RelayMutations) (*relaydesktop.Adapter, error) {
	if err := connectordesktop.Owned(chat != nil, computer != nil); err != nil {
		return nil, err
	}
	host := relaydesktop.Host{Facade: chat.Facade() != nil, Peer: chat.Peer(), Owner: chat.Owner()}
	if err := host.Serves(computer.peer, computer.ownerID); err != nil {
		return nil, err
	}
	// Trusted composition shares the same facade before the first read admission.
	// Promotion and subsequent Follow must retain the original facade identity.
	if err := computer.shareChat(chat); err != nil {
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

// relayOwner builds the relay owner over the root's gates, claim set and Store.
func (s *ComputerIngress) relayOwner(turns computerport.RelayChat, mutations computerport.RelayMutations) (*relaysvc.Service, error) {
	return relaysvc.New(relaysvc.Dependencies{Table: &sync.Mutex{}, Effects: &s.effects, State: &s.mu, Root: publication.Borrow(s.root),
		Claim: s.claim, Store: heldStore(s), Identity: s.publicationIdentity, Clock: s.publicationClock,
		Narrow: intentsvc.Policy, Same: reflect.DeepEqual, NewID: desktop.NewID, ValidID: desktop.ValidID, Unavailable: workspacect.StoreUnavailable,
		Invalid: relaydesktop.Invalid, Chat: turns, Routes: s.relayRoute, Mutations: mutations})
}
