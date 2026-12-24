// Package computerroot_test runs the Computer root of one backend: its
// publication, read intents, connector, Settings mutations and self-test over
// one set of locks and one claim set. The module's owners are real. The Access
// Store, the native writer, the journals, the clock and the endpoint are
// doubles, so a test can fail or hold one step of theirs.
//
// The root is composed here from the public constructors of the module, as
// boot/container composes it for the product. These tests therefore prove the
// owners and their joins, not the product's own wiring: tests/integration/startup
// and tests/engine run that.
package computerroot_test

import (
	"cmp"
	"context"
	"maps"
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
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
	approvalct "github.com/legrch/farol/modules/computer/contracts/approval"
	browsect "github.com/legrch/farol/modules/computer/contracts/browse"
	publicationct "github.com/legrch/farol/modules/computer/contracts/publication"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	auditdesktop "github.com/legrch/farol/modules/computer/desktop/audit"
	"github.com/legrch/farol/modules/computer/desktop/check"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/infra/admission"
	processinfra "github.com/legrch/farol/modules/computer/infra/process"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	selftestinfra "github.com/legrch/farol/modules/computer/infra/selftest"
	workspacerpc "github.com/legrch/farol/modules/computer/rpc/workspace"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	publicationpeer "github.com/legrch/farol/modules/task/infra/peer/publication"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
	"github.com/legrch/netgex/rpc"
)

// ComputerIngress is the root as these tests hold it: the four locks its owners
// share, the owners themselves and the parts a test replaces.
type ComputerIngress struct {
	effects            sync.Mutex   // serializes publication/admission IO, never current guards
	approvalProjection sync.RWMutex // joins acknowledged time-only Store changes with Settings
	mu                 sync.Mutex   // root state; the claim set's gate
	guard              struct {
		mu sync.Mutex // the activation fence
	}
	root *publication.Service
	// published is the one contract a neighbor reads root through.
	published           *publicationct.Contract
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
	route               *connectordesktop.Holder
	typed               connectordesktop.Typed // the calls of the typed contract
	taskCurrentSource   taskpublication.Resolver
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *settingsdesktop.Owner
	processes computercapability.ShellSelection
	codexRead *delegation.HostRead
}

// bind gives the root its publication service, the contract over it and the
// holder of its admitted route.
func (s *ComputerIngress) bind(service *publication.Service) {
	s.root, s.published = service, publicationct.New(service)
	s.route = connectordesktop.NewHolder(&s.mu, publication.Borrow(service).Unknown)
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
	return computercapability.IntentRoute{Access: s.store, Issuer: execution.Borrow(route.Issuer), Clock: route.Clock, Install: func() { s.route.Install(route) }}, nil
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
func newComputerConnector(ctx context.Context, root *ComputerIngress, buildID string, journal computerrepo.ConnectorJournal, clock computerport.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (computerclient.ConnectorTransport, error), originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (connector *connectordesktop.Connector, err error) {
	if err := connectordesktop.Owned(root != nil); err != nil {
		return nil, err
	}
	connector, err = connectordesktop.New(ctx, connectordesktop.Dependencies{
		Publications: root.root, Claims: root.claim,
		Identify: connectordesktop.IdentityOf(func() string { return buildID }, root.publicationIdentity),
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
		Typed: root.typed, Journal: journal, Clock: clock, Dial: start, Admission: admission.New(), OriginalStop: originalStop, Restriction: restriction,
		AuditFilter: processinfra.NewScalarFilter(), Observe: connectordesktop.Observer(processinfra.NewObservationWorkspace), ValidRoot: profile.ValidPath,
	})
	return connector, err
}

// ownerMethods is the closed Settings-read surface. An approval is published
// and withdrawn in process only, by the settings' writer.
// It creates no Chat, mutation, process, connector or Task capability.
func (s *ComputerIngress) ownerMethods() map[string]desktop.Method {
	return s.settingsReads().Methods()
}

// Methods registers everything once before Server.New copies the registry. The
// holder selects only a route minted by this root's known publication+actual
// admission; body IDs and the presence of a registered read capability create no
// authority.
func (s *ComputerIngress) Methods() map[string]desktop.Method {
	methods := s.ownerMethods()
	maps.Copy(methods, check.ForOwner(s.checkOwner).Methods())
	maps.Copy(methods, connectordesktop.Selected(s.peer, s.typed, s.route.Selected))
	return methods
}

// openTypedCalls builds the registry of the typed contracts, which has no
// listener, and opens the listed procedures for the desktop. A procedure that is
// registered and not listed here is served nowhere. An interceptor given to the
// server runs once around each call.
func openTypedCalls() (connectordesktop.Typed, error) {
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

// dialConnector starts real connector endpoints that serve the published
// methods, each connection as members makes it.
func dialConnector(members desktop.Sessions) (func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (computerclient.ConnectorTransport, error), error) {
	published, err := desktop.Publish(connectordesktop.Published(), auditdesktop.Published(), delegation.Published())
	if err != nil {
		return nil, err
	}
	return connectordesktop.Listen(published, members), nil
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

// settings is the Settings authority over the parts the root holds now.
func (s *ComputerIngress) settings() settingsdesktop.Source {
	_, approvals := s.store.(accessrepo.OwnerApprovals)
	return settingsdesktop.Source{Root: s.root, Approvals: approvals, Native: s.native, Clock: s.publicationClock}
}

func (s *ComputerIngress) settingsAuthority(ctx context.Context, requested wire.ComputerAuthorityPublication) (*publication.Lease, error) {
	return s.settings().Authority(ctx, requested)
}

// settingsReads is the desktop route of the owner Settings listing.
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
