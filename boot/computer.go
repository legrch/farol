package boot

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	computercapability "github.com/legrch/farol/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/modules/computer/app/ports/client"
	computerpeer "github.com/legrch/farol/modules/computer/app/ports/peer"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	continuitysvc "github.com/legrch/farol/modules/computer/app/services/continuity"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	relaysvc "github.com/legrch/farol/modules/computer/app/services/relay"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	launchcommand "github.com/legrch/farol/modules/computer/command/launch"
	browsect "github.com/legrch/farol/modules/computer/contracts/browse"
	publicationct "github.com/legrch/farol/modules/computer/contracts/publication"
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
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/infra/admission"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	processinfra "github.com/legrch/farol/modules/computer/infra/process"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	selftestinfra "github.com/legrch/farol/modules/computer/infra/selftest"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	stageinfra "github.com/legrch/farol/modules/computer/infra/stage"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/profile"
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
	// published is the one contract a neighbor reads root through.
	published *publicationct.Contract
	// The interface keeps the root joins testable at the native storage
	// boundary. Public construction still takes the concrete qualified Store;
	// it cannot select a weaker authority owner.
	store               accessrepo.Held
	stopOwner           *connectorsvc.OriginalStopOwner
	checkOwner          *connectorsvc.ConnectionCheckOwner
	continuityOwner     *continuitysvc.Service
	intents             *intentsvc.Service // read intents over the root's gates
	native              computerstore.Workspace
	clock               computerport.Clock
	peer                wire.Context
	ownerID, computerID string
	operations          *operationsvc.Service // claim set of this lifetime over mu
	route               *connectordesktop.Route
	taskCurrentSource   taskpublication.Resolver
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *settingsdesktop.Owner
	processes computercapability.ShellSelection
	codexRead *delegation.HostRead
}

// newComputerIngress composes one backend's root and attaches its Chat. Owner
// Settings queries use a real current publication, independently of that Chat
// membership.
func newComputerIngress(store *accessrepo.Store, chat *chatlifecycle.Service, native computerstore.Workspace, peer wire.Context, ownerID, computerID string) (*ComputerIngress, error) {
	if err := settingsdesktop.Composable(peer, ownerID, computerID, store != nil, chat != nil, native != nil); err != nil {
		return nil, err
	}
	continuityOwner, err := continuitysvc.New(store)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	s := &ComputerIngress{store: store, continuityOwner: continuityOwner, native: native, peer: peer, ownerID: ownerID, computerID: computerID}
	root, err := computerRoot(s)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	s.bind(root)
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

// bind gives the root its publication service and the contract over it.
func (s *ComputerIngress) bind(service *publication.Service) {
	s.root, s.published = service, publicationct.New(service)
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
func (s *ComputerIngress) publicationIdentity() computerrepo.PublicationIdentity {
	return computerrepo.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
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

// computerIntents builds the root's read intent owner over the root's own
// effects and state gates, publication service, claim set and Store.
func computerIntents(root *ComputerIngress) (*intentsvc.Service, error) {
	return intentsvc.New(intentsvc.Dependencies{Effects: &root.effects, State: &root.mu, Root: publication.Borrow(root.root), Claim: root.claim,
		Store: heldStore(root), Identity: root.publicationIdentity, Clock: accessrepo.Clock{}, Approvals: systemclock.System{},
		NewID: desktop.NewID, ValidID: desktop.ValidID, Unavailable: workspacect.StoreUnavailable, Issue: execution.Issue, Route: root.intentRoute})
}

// intentRoute selects the native route of one admission; Install publishes it
// inside the admission's commit.
func (s *ComputerIngress) intentRoute(current computerpeer.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computercapability.IntentRoute, error) {
	route, err := connectordesktop.NewRoute(s.store, current, execution.Ceiling{Participant: participant, Approval: approval}, s.native, accessrepo.Clock{})
	if err != nil {
		return computercapability.IntentRoute{}, err
	}
	return computercapability.IntentRoute{Access: s.store, Issuer: execution.Borrow(route.Issuer), Clock: route.Clock, Install: func() { s.route = route }}, nil
}

// relayRoute selects the native route of one Chat attachment.
func (s *ComputerIngress) relayRoute(current computerpeer.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computercapability.RelayRoute, error) {
	route, err := connectordesktop.NewRoute(s.store, current, execution.Ceiling{Participant: participant, Approval: approval}, s.native, s.publicationClock())
	if err != nil {
		return nil, err
	}
	return &relaydesktop.Route{Contract: route.Contract, Issuer: route.Issuer, Clock: route.Clock, Failure: connectordesktop.RouteFailure}, nil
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
func settingsMutations(computer *ComputerIngress, writes computercapability.RelayMutations) (*settingsdesktop.Owner, error) {
	if err := connectordesktop.Owned(computer != nil); err != nil {
		return nil, err
	}
	return settingsdesktop.NewOwner(settingsdesktop.OwnerDependencies{Root: computer, Identity: computer.publicationIdentity, Renew: computer.refreshCurrentApproval,
		Authority: settingsdesktop.Approval(computer.settingsAuthority),
		Clock:     func() computerport.Clock { return computer.clock }, Fallback: accessrepo.Clock{},
		Claim: computer.claim, Claims: computer.operations, Writes: writes})
}

// selfTest is the self-test over the slots of connector. Everything is read
// from the root when called.
func (s *ComputerIngress) selfTest(connector *connectordesktop.Connector) selftestdesktop.Join[*connectordesktop.Slot, connectordesktop.SlotPort] {
	return selftestdesktop.Join[*connectordesktop.Slot, connectordesktop.SlotPort]{Sessions: connector.Service, Host: connector, Root: &selftestdesktop.Root[*connectordesktop.Slot]{
		Owner:    func() selftestdesktop.Owner { return selftestdesktop.Owner(s.mutations.Scratch()) },
		Joined:   func() bool { return s.mutations.Joined(s) },
		Identity: selftestdesktop.IdentityOf(s.publicationIdentity),
		Launch:   func() computercapability.ShellSelection { return connectordesktop.SelectShell(s.processes) },
		Route:    selftestdesktop.Routes(connectordesktop.SlotRoute[*connectordesktop.Slot]),
		Bridge: selftestdesktop.Bridge{Failure: selftestinfra.Failure, FileRequest: selftestinfra.FileRequest, Outcome: selftestinfra.Outcome,
			Checks: func(w selftestdesktop.Workspace) selftestdesktop.Checker { return selftestinfra.Workspace(w) },
			Shell: func(config selftestdesktop.ShellConfig) selftestdesktop.Process {
				return selftestinfra.NewShell(selftestinfra.ShellConfig(config))
			}}}}
}

// newComputerConnector composes the one connector of a root. Its admission is
// constructed here, once per backend lifetime, and the late parts are read from
// the root when called.
func newComputerConnector(ctx context.Context, root *ComputerIngress, journal computerrepo.ConnectorJournal, clock computerport.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (computerclient.ConnectorTransport, error), originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (connector *connectordesktop.Connector, err error) {
	if err := connectordesktop.Owned(root != nil); err != nil {
		return nil, err
	}
	connector, err = connectordesktop.New(ctx, connectordesktop.Dependencies{
		Publications: root.root, Claims: root.claim,
		Identify: connectordesktop.IdentityOf(func() string { return BuildID }, root.publicationIdentity),
		Native:   func() computerstore.Workspace { return root.native },
		Status: func(ctx context.Context) (uint64, bool, error) {
			status, err := root.store.Status(ctx)
			return status.Generation, status.ApprovalPresent, err
		},
		Authority: connectordesktop.Approval(root.settingsAuthority),
		Writer:    func() connectordesktop.Writer { return connectordesktop.WriterOf(root.mutations.Writer(root)) },
		Shell:     func() computercapability.ShellSelection { return root.processes },
		Reads: func(slot *connectordesktop.Slot) (map[string]desktop.Method, *connectordomain.CodexRead) {
			return root.codexMethods(connector.Lifetime, slot)
		},
		Journal: journal, Clock: clock, Dial: start, Admission: admission.New(), OriginalStop: originalStop, Restriction: restriction,
		AuditFilter: processinfra.NewScalarFilter(), Observe: connectordesktop.Observer(processinfra.NewObservationWorkspace), ValidRoot: profile.ValidPath,
	})
	return connector, err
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

// relayOwner builds the relay owner over the root's gates, claim set and Store.
func (s *ComputerIngress) relayOwner(turns computerpeer.RelayChat, mutations computercapability.RelayMutations) (*relaysvc.Service, error) {
	return relaysvc.New(relaysvc.Dependencies{Table: &sync.Mutex{}, Effects: &s.effects, State: &s.mu, Root: publication.Borrow(s.root),
		Claim: s.claim, Store: heldStore(s), Identity: s.publicationIdentity, Clock: s.publicationClock,
		Narrow: intentsvc.Policy, Same: reflect.DeepEqual, NewID: desktop.NewID, ValidID: desktop.ValidID, Unavailable: workspacect.StoreUnavailable,
		Invalid: relaydesktop.Invalid, Chat: turns, Routes: s.relayRoute, Mutations: mutations})
}

// composeSettings builds the Settings mutation route of a mutable profile: the
// mutation journal, the stage owner, the mutation owner, pending edit delivery
// and the Shell selection. External MCP and Settings share that journal, native
// owner, retained attempt map and retirement fence; no second executor opens.
func (r *NativeRuntime) composeSettings(ctx, lifetime context.Context, launch launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config], computer profile.Root, peer wire.Context, files *filesystem.Policies) (err error) {
	r.mutationStore, err = mutationrepo.New(ctx, mutationrepo.Root{Path: computer.Path, Device: computer.Device, Inode: computer.Inode, OwnerUID: computer.OwnerUID})
	if err != nil {
		return err
	}
	selection := mutationrepo.SettledSelection{OwnerID: launch.OwnerID, ProfileID: launch.Profile.ProfileID, ComputerID: launch.ComputerID}
	r.historicalProcessUnknown, err = r.mutationStore.FreshHistory(ctx, r.fresh != nil, selection)
	if err != nil {
		return err
	}
	baseline := r.mutationStore.StagingBaseline(ctx, selection)
	r.stageOwner, err = stageinfra.New(r.profile)
	if err != nil {
		return err
	}
	r.mutations, err = settingsMutations(r.ingress, computercapability.RelayMutations{Repository: r.mutationStore, Native: files, Digester: filesystem.Digester{}})
	if err != nil {
		return err
	}
	_, _ = r.mutations.SelfTest.Configure(context.Background(), selftestsvc.ConfigureCommand{Baseline: baseline, Owner: r.stageOwner, Lifetime: lifetime})
	r.settingsStore, err = settingsdesktop.NewExchange(lifetime, peer)
	if err != nil {
		return err
	}
	r.settingsDelivery, err = r.mutations.Delivery(r.settingsStore)
	if err != nil {
		return err
	}
	if _, _, err := r.profile.Roots(); err != nil {
		return err
	}
	r.ingress.mutations = r.mutations
	r.ingress.processes = shellinfra.Selection(lifetime, launch.Shell, accessrepo.Clock{}, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode), desktop.ValidID)
	return nil
}
