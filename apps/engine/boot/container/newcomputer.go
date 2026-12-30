package container

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/boot/bind"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	connectionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	stopsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/stop"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	nativeboot "github.com/legrch/farol/apps/engine/modules/computer/infra/boot"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

func newComputer(lifetime context.Context, stores *storageArea) *computerArea {
	return &computerArea{lifetime: lifetime, buildID: stores.buildID, launch: stores.launch,
		peer: stores.peer(), stores: stores, owned: stores.owned}
}

func (a *computerArea) settings() *settingsArea {
	return &settingsArea{lifetime: a.lifetime, launch: a.launch, peer: a.peer, stores: a.stores, computers: a, owned: a.owned}
}

func (r *nativeRuntime) currentTunnel() tunnelsvc.Current {
	return func() *tunnelsvc.Service { return r.tunnel }
}

func (r *nativeRuntime) window() connectionsvc.Window {
	return func() *connectionsvc.Service { return r.connection }
}

// computerArea wires one backend's Computer: its file policies, ingress,
// connector and the Stop owner.
type computerArea struct {
	lifetime context.Context
	buildID  string
	launch   launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]
	peer     wire.Context
	stores   *storageArea
	owned    *owners
	// files is set by the step that reads the file policies.
	files *filesystem.Policies
	// confirmations is what the connector tells of a call of ChatGPT.
	confirmations settingssvc.Confirmations

	ingresses  assembly.Lazy[*ComputerIngress]
	journals   assembly.Lazy[*accessrepo.ConnectorJournal]
	connectors assembly.Lazy[*Connector]
	stops      assembly.Once[*stopsvc.Owner]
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
func (a *computerArea) connector() (*Connector, error) {
	return a.connectors.Get(func() (*Connector, error) {
		journal, err := a.journal()
		if err != nil {
			return nil, err
		}
		dial, err := DialConnector(a.owned.launch.members())
		if err != nil {
			return nil, err
		}
		connector, err := a.owned.ingress.connector(a.lifetime, a.buildID, journal, accessrepo.Clock{}, dial, a.owned.store, a.owned.store)
		if err != nil {
			return nil, err
		}
		connector.confirmations = a.confirmations
		a.owned.log = a.stores.operationsLog(a.lifetime, connector.Commands())
		a.owned.support = a.owned.supportOver(a.owned.log.Log)
		connector.Log, err = bind.OperationsLog(a.owned.log)
		return connector, err
	})
}

// stopOwner is the root-selected Go owner over the native boot reader. No
// renderer can construct a Stop admission; an unqualified empty host lifetime
// fails closed.
func (a *computerArea) stopOwner() *stopsvc.Owner {
	return a.stops.Get(func() *stopsvc.Owner {
		return stopsvc.New(
			a.owned.store, nativeboot.New(), sessionsvc.Stops{Sessions: a.owned.connector.Service},
			stopsvc.Scope{ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID,
				ComputerID: a.launch.ComputerID, BackendGeneration: a.peer.BackendGeneration,
				HostLifetimeID: a.launch.HostLifetimeID},
		)
	})
}

// newComputerIngress composes one backend's root and attaches its Chat. Owner
// Settings queries use a real current publication, independently of that Chat
// membership.
func newComputerIngress(store *accessrepo.Store, chat *chatlifecycle.Service, native computerstore.Files, peer wire.Context, ownerID, computerID string) (*ComputerIngress, error) {
	if err := rootinfra.Composable(peer, ownerID, computerID, store != nil, chat != nil, native != nil); err != nil {
		return nil, err
	}
	typed, err := TypedCalls()
	if err != nil {
		return nil, err
	}
	s := &ComputerIngress{typed: typed, store: store, continuity: store, native: native, peer: peer, ownerID: ownerID, computerID: computerID}
	if err := s.compose(); err != nil {
		return nil, connectorrpc.CompositionFailure(err)
	}
	s.taskCurrentSource = TaskCurrentSource()
	err = intentsvc.Attach(s.intents, IntentChat(conversation.New(chatlifecycle.For(chat)), nil))
	if err != nil {
		return nil, err
	}
	return s, nil
}

// compose gives the root its locks and the owners that share them.
func (s *ComputerIngress) compose() (err error) {
	s.held = rootinfra.Root{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Store: func() accessrepo.Held { return s.store }, Native: func() computerstore.Files { return s.native },
		Clock: s.publicationClock, Identity: s.publicationIdentity, Claim: s.claim}
	s.root, s.operations, err = ComputerPublication(s.held)
	if err != nil {
		return err
	}
	s.published = publicationct.New(publication.Borrow(s.root))
	s.intents, s.route, err = ComputerIntents(s.held, s.root, func() *operationsvc.Service { return s.operations })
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
	return accessrepo.NewPublication(held.Store)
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
func (s *ComputerIngress) publicationIdentity() authority.PublicationIdentity {
	return authority.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
}

// publicationClock is the root's clock, or the Store's when none was
// selected.
func (s *ComputerIngress) publicationClock() computerport.Clock {
	return rootinfra.PublicationClock(s.clock)
}

// freezeForRetirement joins the original publication/admission work under
// its existing effects gate. Closure is permanent even if withdrawal or later
// capture fails.
func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	if err := connectorrpc.Owned(s != nil); err != nil {
		return err
	}
	_, err := s.root.Freeze(ctx, publication.FreezeCommand{})
	return err
}

// ComputerIntents builds a root's read intent owner over the root's own effects
// and state gates, publication service, claim set and Store, with the holder of
// the route that an admission installs inside its commit.
func ComputerIntents(held rootinfra.Root, root *publication.Service, claims func() *operationsvc.Service) (*intentsvc.Service, *execution.Holder, error) {
	holder := execution.NewHolder(held.State, publication.Borrow(root).Unknown)
	intents, err := intentsvc.New(intentsvc.Dependencies{Effects: held.Effects, State: held.State, Root: publication.Borrow(root), Claim: held.Claim,
		ClaimAdmission: operationsvc.AdmissionClaim(claims, publication.Borrow(root).AdmissionBarred),
		Store:          heldStore(held), Identity: held.Identity, Clock: accessrepo.Clock{}, Approvals: systemclock.System{},
		NewID: envelope.NewID, ValidID: envelope.ValidID, Unavailable: workspacect.StoreUnavailable, Issue: execution.Issue,
		Route: execution.Admission(holder, func() repo.AccessRepository { return held.Store() }, held.Native, accessrepo.Clock{}, workspacerpc.RouteFailure)})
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
	return workspacerpc.Selected(held.Peer(), typed, route.Selected)
}
