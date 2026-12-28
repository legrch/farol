package container

import (
	"cmp"
	"context"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	connectionpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/connection"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	continuitysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/continuity"
	execution "github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	hostsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/inbound/desktop/connector"
	connectionct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/connection"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	nativeboot "github.com/legrch/farol/apps/engine/modules/computer/infra/boot"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	selftestinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/selftest"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// ComputerIngress belongs to trusted root composition. It never restores live
// membership from history, an operation body or approval. Publication and actual
// Chat admission are separate one-shot effects. The first slice admits only fresh
// ordinary list/read intents; it performs no browser/provider dispatch.
//
// The root's four locks are constructed once, in compose. The publication
// service owns the fence, the uncertainty, the retirement, the publication
// record and the attached renewal they guard (see its lock order). The read
// intent service takes the same instances for the previews and consumed Task and
// Turn IDs; the connector's route holder takes the state lock.
type ComputerIngress struct {
	// held is this root as its owners share it.
	held rootinfra.Root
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
	operations          *operationsvc.Service // claim set of this lifetime over the state lock
	route               *execution.Holder
	typed               workspacerpc.Typed // the calls of the typed contract
	taskCurrentSource   publicationpeer.Resolver
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *writeOwner
	processes computercapability.ShellSelection
	codexRead *selection.HostRead
	handoff   *handoffsvc.Run
}

// computerArea wires one backend's Computer: its file policies, ingress,
// connector and the Stop and connection check owners.
type computerArea struct {
	lifetime context.Context
	buildID  string
	launch   launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]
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
		dial, err := DialConnector(a.owned.launch.members(hostsvc.Desktop{Owner: a.owned.desktopFacts}.Work))
		if err != nil {
			return nil, err
		}
		connector, err := a.owned.ingress.connector(a.lifetime, a.buildID, journal, accessrepo.Clock{}, dial, a.owned.store, a.owned.store)
		if err != nil {
			return nil, err
		}
		a.owned.log = a.stores.operationsLog(a.lifetime, connector.Commands())
		a.owned.support = a.owned.supportOver(a.owned.log.Log)
		connector.Log, err = bind.OperationsLog(a.owned.log)
		return connector, err
	})
}

// stopOwner is the root-selected Go owner over the native boot reader. No
// renderer can construct a Stop admission; an unqualified empty host lifetime
// fails closed.
func (a *computerArea) stopOwner() *connectorsvc.OriginalStopOwner {
	return a.stops.Get(func() *connectorsvc.OriginalStopOwner {
		return connectorsvc.NewOriginalStopOwner(
			a.owned.store, nativeboot.New(), sessionsvc.Stops{Sessions: a.owned.connector.Sessions()},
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
			a.owned.store, sessionsvc.Checks{Sessions: a.owned.connector.Sessions()}, connectorinfra.Digest{}, connectorsvc.ConnectionCheckScope{
				ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID,
				ComputerID: a.launch.ComputerID,
			},
		)
	})
}

// connection is what the checks' owner says of its connection, as Chat asks it.
func (s *ComputerIngress) connection() *connectionpeer.Peer {
	return connectionpeer.New(connectionct.New(s.checkOwner))
}

// newComputerIngress composes one backend's root and attaches its Chat. Owner
// Settings queries use a real current publication, independently of that Chat
// membership.
func newComputerIngress(store *accessrepo.Store, chat *chatlifecycle.Service, native computerstore.Workspace, peer wire.Context, ownerID, computerID string) (*ComputerIngress, error) {
	if err := rootinfra.Composable(peer, ownerID, computerID, store != nil, chat != nil, native != nil); err != nil {
		return nil, err
	}
	continuityOwner, err := continuitysvc.New(store)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	typed, err := TypedCalls()
	if err != nil {
		return nil, err
	}
	s := &ComputerIngress{typed: typed, store: store, continuityOwner: continuityOwner, native: native, peer: peer, ownerID: ownerID, computerID: computerID}
	if err := s.compose(); err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	s.taskCurrentSource = TaskCurrentSource()
	_, err = s.intents.Attach(context.Background(), intentsvc.AttachCommand{Chat: IntentChat(conversation.New(chat), nil)})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// compose gives the root its locks and the owners that share them.
func (s *ComputerIngress) compose() (err error) {
	s.held = rootinfra.Root{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Store: func() accessrepo.Held { return s.store }, Native: func() computerstore.Workspace { return s.native },
		Clock: s.publicationClock, Identity: s.publicationIdentity, Claim: s.claim}
	s.root, s.operations, err = ComputerPublication(s.held)
	if err != nil {
		return err
	}
	s.published = publicationct.New(s.root)
	s.intents, s.route, err = ComputerIntents(s.held, s.root)
	return err
}

// ComputerPublication builds a root's publication service over the root's lock
// instances: effects serializes publication and admission IO, projection joins
// acknowledged time-only Store changes with Settings, and fence is the
// activation fence. The one claim set is gated by the state lock, so a poison
// and a claim stay one serialized decision.
func ComputerPublication(held rootinfra.Root) (root *publication.Service, operations *operationsvc.Service, err error) {
	root, err = publication.New(publication.Dependencies{Effects: held.Effects, Projection: held.Projection, Fence: held.Fence, State: held.State,
		Claims: func(state publication.Gate, revoked func() bool) (_ publication.Claims, err error) {
			operations, err = operationsvc.New(operationsvc.Dependencies{Gate: state, Revoked: revoked, Valid: envelope.ValidID, Unavailable: workspacect.StoreUnavailable})
			return publication.ClaimFunc(held.Claim), err
		},
		Store: heldStore(held), Codec: connectorinfra.Digest{}, Identity: held.Identity,
		Clock: held.Clock, Timers: systemclock.System{}, NewID: envelope.NewID, Unavailable: workspacect.StoreUnavailable,
		PublicationUnknown: publication.PublicationUnknown})
	return root, operations, err
}

// heldStore adapts the Store the root holds when it is used.
func heldStore(held rootinfra.Root) accessrepo.Publication {
	return accessrepo.NewPublication(held.Store, workspacect.StoreUnavailable)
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

// renewal refreshes the attached renewal, or the owner's own publication when
// none is attached.
func renewal(root *publication.Service) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := root.Refresh(ctx, publication.RefreshCommand{Attached: true})
		return err
	}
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

// ComputerIntents builds a root's read intent owner over the root's own effects
// and state gates, publication service, claim set and Store, with the holder of
// the route that an admission installs inside its commit.
func ComputerIntents(held rootinfra.Root, root *publication.Service) (*intentsvc.Service, *execution.Holder, error) {
	holder := execution.NewHolder(held.State, publication.Borrow(root).Unknown)
	intents, err := intentsvc.New(intentsvc.Dependencies{Effects: held.Effects, State: held.State, Root: publication.Borrow(root), Claim: held.Claim,
		Store: heldStore(held), Identity: held.Identity, Clock: accessrepo.Clock{}, Approvals: systemclock.System{},
		NewID: envelope.NewID, ValidID: envelope.ValidID, Unavailable: workspacect.StoreUnavailable, Issue: execution.Issue,
		Route: func(current computerpeer.CurrentTaskAdmission, participant authority.Participant, approval authority.Approval) (computercapability.IntentRoute, error) {
			store := held.Store()
			route, err := execution.NewRoute(store, current, execution.Ceiling{Participant: participant, Approval: approval}, held.Native(), accessrepo.Clock{})
			if err != nil {
				return computercapability.IntentRoute{}, workspacerpc.RouteFailure(err)
			}
			return computercapability.IntentRoute{Access: store, Issuer: execution.Borrow(route.Issuer), Clock: route.Clock, Install: func() { holder.Install(route) }}, nil
		}})
	return intents, holder, err
}

// Methods registers everything once before Server.New copies the registry.
func (s *ComputerIngress) Methods() map[string]envelope.Method {
	return ComputerMethods(s.held, s.route, s.typed)
}

// ComputerMethods is the calls of the admitted route of a root. An approval is
// published and withdrawn in process only, by the settings' writer. The holder
// selects only a route minted by this root's known publication+actual admission;
// body IDs and the presence of a registered read capability create no authority.
func ComputerMethods(held rootinfra.Root, route *execution.Holder, typed workspacerpc.Typed) map[string]envelope.Method {
	return workspacerpc.Selected(peerOf(held), typed, route.Selected)
}

// peerOf is the desktop peer a root serves.
func peerOf(held rootinfra.Root) wire.Context {
	identity := held.Identity()
	return wire.Context{ProfileId: identity.ProfileID, BackendGeneration: identity.BackendGeneration}
}

// handoffGroup is the methods of the handoff for one connector slot, where the launch
// turned it on.
func handoffGroup(handoff *handoffsvc.Run, parts *connectordesktop.Parts) invocation.Group {
	return bind.Handoff(handoff.Over(capability.HandoffSlot{Read: parts.Route.LendRead, Published: connectorsvc.Lent{Owner: parts.Owner, Unavailable: workspacect.StoreUnavailable}.Published, Stopped: envelope.StopOf,
		Write: func(ctx context.Context) (time.Time, func(context.Context) error, error) {
			return parts.Route.Lend(ctx, authority.Write)
		}}))
}

// selfTest selects the current slot of connector for one self-test request of
// this root.
func (s *ComputerIngress) selfTest(connector *connectordesktop.Connector) func(context.Context) (*selftestsvc.Slot, error) {
	return selftestsvc.Selection(sessionsvc.SelfTests(connector.Service),
		ConnectorSelfTest(s.held, s.root, connector, func() selftestsvc.Scratch { return s.mutations.Scratch() },
			func() bool { return s.mutations.Joined(mutationsvc.RootOf(s.root)) }, func() computercapability.ShellSelection { return s.processes }))
}

// SelfTestBoundary is what every self-test takes from outside the application.
func SelfTestBoundary() selftestsvc.Boundary {
	return selftestsvc.Boundary{Valid: envelope.ValidID, Gate: func() selftestsvc.Gate { return &sync.Mutex{} },
		Invalid: selftestinfra.Invalid, Unavailable: workspacect.StoreUnavailable, Failure: selftestinfra.Failure}
}

// ConnectorSelfTest is the self-test of a root over one slot of connector.
// Everything is read from the root when called.
func ConnectorSelfTest(held rootinfra.Root, root *publication.Service, connector *connectordesktop.Connector, scratch func() selftestsvc.Scratch, joined func() bool,
	shell func() computercapability.ShellSelection) func(*connectordesktop.Slot) selftestsvc.Connector {
	return func(slot *connectordesktop.Slot) selftestsvc.Connector {
		port := connector.SlotPort(slot)
		confirm := connector.Confirm(slot)
		return selftestsvc.Connector{Boundary: SelfTestBoundary(), Slot: port, Confirm: confirm, Authority: connector.SettingsCurrent,
			Scratch:  scratch,
			Joined:   joined,
			Identity: selftestsvc.IdentityOf(held.Identity),
			Files:    mutationsvc.SelfTestSlot{Connector: connector.Writes, Slot: port},
			Commands: processsvc.SelfTest{Connector: connector.Runs, Slot: port, Confirm: confirm,
				Launch: func() computercapability.ShellSelection {
					return processsvc.SelectShell(shell(), processct.ServiceFailure)
				}},
			Checks: func() computercapability.SelfTestChecks {
				native, route := connectordesktop.SlotRoute(slot)
				return workspacesvc.SelfTest{Execution: port.Execution, Native: native, Call: selftestinfra.Calls(func() workspacerpc.Route { return workspacerpc.RouteOf(route()) })}
			}}
	}
}

// SelfTestSelection selects the slot of one self-test request from the self-test
// that current gives then.
func SelfTestSelection(current func() func(context.Context) (*selftestsvc.Slot, error)) func(context.Context) (*selftestsvc.Slot, error) {
	return func(ctx context.Context) (*selftestsvc.Slot, error) { return current()(ctx) }
}
