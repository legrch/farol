package container

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/boot/bind"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	hostcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/host"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/stop"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	custodyapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	publicationrules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	folderrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/folder"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	nativeboot "github.com/legrch/farol/apps/engine/modules/computer/infra/boot"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/filesystem"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

// computerOwners are the owners of Computer.
type computerOwners struct {
	store                    *accessrepo.Store
	ingress                  *ComputerIngress
	connector                *Connector
	mutations                *writeOwner
	settingsDelivery         *delivery.Capability
	settings                 *settingssvc.Service
	settingsClaim            func(string) error // of the document's own set, which outlives the root's
	custody                  *custodyapp.Service
	approved                 *foldercap.Capability
	folders                  *foldersvc.Service
	folderAdmissions         folderrpc.Admissions
	tunnel                   *tunnelcap.Capability
	desktopTunnel            *tunnelsvc.Service // the desktop's use cases over tunnel
	mutationStore            *mutationrepo.Repository
	historicalProcessUnknown bool
	support                  func() *evidencerpc.Server // the support report over the connector's log
	connectionOwners
}

// computer is Computer's owners.
func (r *container) computer() *computerOwners { return &r.computers }

// connectionOwners are the owners of the connection's life and of the
// authority, with their desktop routes. A launch without a state directory has
// the facts alone.
type connectionOwners struct {
	// desktopFacts is what only the desktop knows, as it last pushed it.
	desktopFacts *hostcap.Capability
	// slot is the connector's one task: a start, a stop for a change and every
	// check claim this one.
	slot *admission.Slot
	// reserving and starting are the owners of the authority and of the starts as
	// the owner of the key asks them. That one is composed first and asks when a
	// key changes.
	reserving  lateReservation
	authority  *authoritycap.Capability
	holds      *authoritysvc.Service
	starting   lateStarts
	connection *connectioncap.Capability
	// log is the operations log of this backend.
	log *operations.Capability
}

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
	// browsing reads the approved folders of this root.
	browsing *browsecap.Capability
	// The interface keeps the root joins testable at the native storage
	// boundary. Public construction still takes the concrete qualified Store;
	// it cannot select a weaker authority owner.
	store accessrepo.Held
	// continuity is the same Store's record of folder changes.
	continuity          computerrepo.ContinuityCustody
	stopOwner           *stop.Capability
	intents             *intentsvc.Service // read intents over the root's gates
	native              computerstore.Files
	approvals           computerpeer.IntentClock // of the account approvals
	peer                wire.Context
	ownerID, computerID string
	operations          *claimcap.Capability // claim set of this lifetime over the state lock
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

func newComputer(lifetime context.Context, stores *storageArea) *computerArea {
	return &computerArea{lifetime: lifetime, buildID: stores.buildID, launch: stores.launch,
		peer: stores.peer(), stores: stores, owned: stores.owned}
}

func (a *computerArea) settings() *settingsArea {
	return &settingsArea{lifetime: a.lifetime, launch: a.launch, peer: a.peer, stores: a.stores, computers: a, owned: a.owned}
}

// The owners below the connection are composed before it and tell it what moved,
// so each word finds it when it is spoken.
func (r *container) connectionMoved() { r.computer().connection.Moved() }

func (r *container) connectionCommanded(ctx context.Context, answered bool) {
	r.computer().connection.Commanded(ctx, answered)
}

// computerArea wires one backend's Computer: its file policies, ingress,
// connector and the Stop owner.
type computerArea struct {
	lifetime context.Context
	buildID  string
	launch   launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]
	peer     wire.Context
	stores   *storageArea
	owned    *container
	// files is set by the step that reads the file policies.
	files *filesystem.Policies
	// confirmations is what the connector tells of a call of ChatGPT.
	confirmations settingssvc.Confirmations

	ingresses  assembly.Lazy[*ComputerIngress]
	journals   assembly.Lazy[*accessrepo.ConnectorJournal]
	connectors assembly.Lazy[*Connector]
	stops      assembly.Once[*stop.Capability]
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
		return newComputerIngress(a.owned.computer().store, a.owned.chat().lifecycle, a.files, a.peer, a.launch.OwnerID, a.launch.ComputerID)
	})
}

func (a *computerArea) journal() (*accessrepo.ConnectorJournal, error) {
	return a.journals.Get(func() (*accessrepo.ConnectorJournal, error) {
		return accessrepo.NewConnectorJournal(a.owned.computer().store)
	})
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
		connector, err := a.owned.computer().ingress.connector(a.lifetime, a.buildID, journal, accessrepo.Clock{}, dial, a.owned.computer().store, a.owned.computer().store)
		if err != nil {
			return nil, err
		}
		connector.confirmations = a.confirmations
		a.owned.computer().log = a.stores.operationsLog(a.lifetime, connector.Commands())
		a.owned.computer().support = a.owned.computer().supportOver(a.owned.computer().log.Log)
		connector.Log, err = bind.OperationsLog(a.owned.computer().log)
		return connector, err
	})
}

// stopOwner is the root-selected Go owner over the native boot reader. No
// renderer can construct a Stop admission; an unqualified empty host lifetime
// fails closed.
func (a *computerArea) stopOwner() *stop.Capability {
	return a.stops.Get(func() *stop.Capability {
		return stop.New(
			a.owned.computer().store, nativeboot.New(), sessionsvc.Stops{Sessions: a.owned.computer().connector.Service},
			stop.Scope{ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID,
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
	s := &ComputerIngress{typed: typed, store: store, continuity: store, native: native, approvals: systemclock.System{}, peer: peer, ownerID: ownerID, computerID: computerID}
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
		Clock: func() computerport.Clock { return accessrepo.Clock{} }, Approvals: func() computerpeer.IntentClock { return s.approvals }, Identity: s.publicationIdentity, Claim: s.claim}
	s.root, s.operations, err = ComputerPublication(s.held)
	if err != nil {
		return err
	}
	s.published = publicationct.New(publication.Borrow(s.root))
	s.browsing = Browsing(s.held, s.root)
	s.intents, s.route, err = ComputerIntents(s.held, s.root, func() *claimcap.Capability { return s.operations })
	return err
}

// ComputerPublication builds a root's publication service over the root's lock
// instances: effects serializes publication and admission IO, projection joins
// acknowledged time-only Store changes with Settings, and fence is the
// activation fence. The one claim set is gated by the state lock, so a poison
// and a claim stay one serialized decision.
func ComputerPublication(held rootinfra.Root) (root *publication.Service, operations *claimcap.Capability, err error) {
	root, err = publication.New(publication.Dependencies{Effects: held.Effects, Projection: held.Projection, Fence: held.Fence, State: held.State,
		Claims: func(state publication.Gate, revoked func() bool) (_ publication.Claims, err error) {
			operations, err = claimcap.New(claimcap.Dependencies{Gate: state, Revoked: revoked, Valid: envelope.ValidID, Unavailable: workspacedomain.Unavailable})
			return publication.ClaimFunc(held.Claim), err
		},
		Store: heldStore(held), Codec: connectorinfra.Digest{}, Identity: held.Identity,
		Clock: held.Clock, Timers: systemclock.System{}, NewID: envelope.NewID, Unavailable: workspacedomain.Unavailable,
		PublicationUnknown: publicationrules.Unknown})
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
	_, err := s.operations.Claim(context.Background(), claimcap.ClaimCommand{OperationID: operation})
	return err
}

// publicationIdentity is the root identity a publication belongs to.
func (s *ComputerIngress) publicationIdentity() authority.PublicationIdentity {
	return authority.PublicationIdentity{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, ComputerID: s.computerID}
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
func ComputerIntents(held rootinfra.Root, root *publication.Service, claims func() *claimcap.Capability) (*intentsvc.Service, *execution.Holder, error) {
	holder := execution.NewHolder(held.State, publication.Borrow(root).Unknown)
	intents, err := intentsvc.New(intentsvc.Dependencies{Effects: held.Effects, State: held.State, Root: publication.Borrow(root), Claim: held.Claim,
		ClaimAdmission: claimcap.AdmissionClaim(claims, publication.Borrow(root).AdmissionBarred),
		Store:          heldStore(held), Identity: held.Identity, Clock: accessrepo.Clock{}, Approvals: held.Approvals,
		NewID: envelope.NewID, ValidID: envelope.ValidID, Unavailable: workspacedomain.Unavailable, Issue: execution.Issue,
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
