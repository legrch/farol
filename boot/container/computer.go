package container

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
	launchcommand "github.com/legrch/farol/modules/computer/command/launch"
	publicationct "github.com/legrch/farol/modules/computer/contracts/publication"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/desktop/check"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/desktop/continuity"
	intentdesktop "github.com/legrch/farol/modules/computer/desktop/intent"
	policydesktop "github.com/legrch/farol/modules/computer/desktop/policy"
	relaydesktop "github.com/legrch/farol/modules/computer/desktop/relay"
	selftestdesktop "github.com/legrch/farol/modules/computer/desktop/selftest"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/desktop/stop"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/infra/admission"
	nativeboot "github.com/legrch/farol/modules/computer/infra/boot"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	processinfra "github.com/legrch/farol/modules/computer/infra/process"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	selftestinfra "github.com/legrch/farol/modules/computer/infra/selftest"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	"github.com/legrch/farol/pkg/assembly"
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
// consumed Task and Turn IDs; the connector's route holder takes the state lock.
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
	route               *connectordesktop.Holder
	taskCurrentSource   taskpublication.Resolver
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *settingsdesktop.Owner
	processes computercapability.ShellSelection
	codexRead *delegation.HostRead
}

// computerArea wires one backend's Computer: its file policies, ingress,
// connector and the Stop and connection check owners.
type computerArea struct {
	lifetime context.Context
	buildID  string
	launch   launchcommand.Launch[*delegation.ReadLaunch, *shellinfra.Config]
	peer     wire.Context
	stores   *storageArea
	owned    *owners
	// files is set by the step that reads the file policies.
	files *filesystem.Policies

	ingresses  assembly.Lazy[*ComputerIngress]
	journals   assembly.Lazy[*accessrepo.ConnectorJournal]
	connectors assembly.Lazy[*connectordesktop.Connector]
	stops      assembly.Once[*connectorsvc.OriginalStopOwner]
	checks     assembly.Once[*connectorsvc.ConnectionCheckOwner]
}

// readPolicies reads the file policies over HOME and the running image; the
// Computer root is protected from them.
func (a *computerArea) readPolicies() (*filesystem.Policies, error) {
	computer := a.stores.computer
	return filesystem.NewPolicies(a.launch.Home, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode))
}

// ingress is the root's ingress over the opened Store and the started Chat.
func (a *computerArea) ingress() (*ComputerIngress, error) {
	return a.ingresses.Get(func() (*ComputerIngress, error) {
		return newComputerIngress(a.owned.store, a.owned.chat, a.files, a.peer, a.launch.OwnerID, a.launch.ComputerID)
	})
}

func (a *computerArea) journal() (*accessrepo.ConnectorJournal, error) {
	return a.journals.Get(func() (*accessrepo.ConnectorJournal, error) { return accessrepo.NewConnectorJournal(a.owned.store) })
}

// connector is the one connector over the ingress.
func (a *computerArea) connector() (*connectordesktop.Connector, error) {
	return a.connectors.Get(func() (*connectordesktop.Connector, error) {
		journal, err := a.journal()
		if err != nil {
			return nil, err
		}
		connector, err := newComputerConnector(a.lifetime, a.owned.ingress, a.buildID, journal, accessrepo.Clock{}, dialConnector, a.owned.store, a.owned.store)
		if err != nil {
			return nil, err
		}
		connector.Log = a.stores.operationsLog(a.lifetime, connector.ProcessEnd)
		return connector, nil
	})
}

func dialConnector(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (computerclient.ConnectorTransport, error) {
	listener, err := desktop.StartConnector(ctx, binding, methods)
	return connectordesktop.NewListener(listener), err
}

// stopOwner is the root-selected Go owner over the native boot reader. No
// renderer can construct a Stop admission; an unqualified empty host lifetime
// fails closed.
func (a *computerArea) stopOwner() *connectorsvc.OriginalStopOwner {
	return a.stops.Get(func() *connectorsvc.OriginalStopOwner {
		return connectorsvc.NewOriginalStopOwner(
			a.owned.store, nativeboot.New(), a.owned.connector,
			connectorsvc.StopScope{ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID,
				ComputerID: a.launch.ComputerID, BackendGeneration: a.peer.BackendGeneration,
				HostLifetimeID: a.launch.HostLifetimeID},
		)
	})
}

// checkOwner is the one Go owner for the explicitly clicked connection check.
// It shares the existing Access Store lifetime lock and native connector
// instance; no startup/browser Send is performed by composition.
func (a *computerArea) checkOwner() *connectorsvc.ConnectionCheckOwner {
	return a.checks.Get(func() *connectorsvc.ConnectionCheckOwner {
		return connectorsvc.NewConnectionCheckOwner(
			a.owned.store, a.owned.connector, connectordesktop.Digest{}, connectorsvc.ConnectionCheckScope{
				ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID,
				ComputerID: a.launch.ComputerID,
			},
		)
	})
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

// SettingsPolicyMethods is the rules of the saved settings. They are pure, so a
// launch-less serve registers them too.
func SettingsPolicyMethods() map[string]desktop.Method { return policydesktop.Methods() }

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
	maps.Copy(methods, connectordesktop.Selected(s.peer, s.route.Selected))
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
