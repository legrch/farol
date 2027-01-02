package container

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/custody"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/host"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/stop"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerlaunch "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	publicationapi "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/boot"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/socket"
)

// lateConfirmations connects ChatGPT to the settings writer once it is ready.
type lateConfirmations struct{ *settings.Capability }

// computerOwners are the owners of Computer.
type computerOwners struct {
	store                    *access.Repo
	ingress                  *ComputerIngress
	shared                   *ConnectorParts
	chatGPT                  *Connector
	local                    *Connector
	confirmations            lateConfirmations
	mutations                *owner.Capability
	settingsDelivery         *delivery.Capability
	settings                 *settings.Capability
	settingsClaim            func(string) error // of the document's own set, which outlives the root's
	custody                  *custody.Capability
	approved                 *foldercap.Capability
	folders                  *folder.Service
	folderGuide              *guide.Service
	tunnel                   *tunnelcap.Capability
	desktopTunnel            *tunnel.Service // the desktop's use cases over tunnel
	mutationStore            *mutation.Repo
	historicalProcessUnknown bool
	support                  func() *evidence.Server // the support report over the connector's log
	connectionOwners
}

// computer is Computer's owners.
func (r *container) computer() *computerOwners {
	return &r.computers
}

// connectionOwners are the owners of the connection's life and of the
// authority, with their desktop routes. A launch without a state directory has
// the facts alone.
type connectionOwners struct {
	// desktopFacts is what only the desktop knows, as it last pushed it.
	desktopFacts *host.Capability
	// slot is the connector's one task: a start, a stop for a change and every
	// check claim this one.
	slot *slot.Capability
	// reserving and starting are the owners of the authority and of the starts as
	// the owner of the key asks them. That one is composed first and asks when a
	// key changes.
	reserving  lateReservation
	authority  *authoritycap.Capability
	holds      *authoritysvc.Service
	starting   lateStarts
	connection *connection.Capability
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
	held access.Root
	root *publicationcap.Capability
	// published is the one contract a neighbor reads root through.
	published *publicationapi.Server
	// browsing reads the approved folders of this root.
	browsing *browse.Capability
	// The interface keeps the root joins testable at the native storage
	// boundary. Public construction still takes the concrete qualified Store;
	// it cannot select a weaker authority owner.
	store access.Held
	// continuity is the same Store's record of folder changes.
	continuity          repo.ContinuityCustody
	stopOwner           *stop.Capability
	intents             *intent.Service // read intents over the root's gates
	native              client.Files
	approvals           peer.IntentClock // of the account approvals
	peer                wire.Context
	ownerID, computerID string
	claimSet            *claim.Capability // claim set of this lifetime over the state lock
	files               *workspacesvc.Service
	typed               workspacerpc.Typed // the calls of the typed contract
	taskCurrentSource   publicationpeer.Resolver
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *owner.Capability
	processes capability.ShellSelection
	handoff   handoff.Deps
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
func (r *container) connectionMoved() {
	r.computer().connection.Moved()
}

func (r *container) connectionCommanded(ctx context.Context, answered bool) {
	r.computer().connection.Commanded(ctx, answered)
}

// computerArea wires one backend's Computer: its file policies, ingress,
// connector and the Stop owner.
type computerArea struct {
	lifetime context.Context
	buildID  string
	launch   computerlaunch.Launch[*tasklaunch.Read, *shell.Config]
	peer     wire.Context
	stores   *storageArea
	owned    *container
	// files is set by the step that reads the file policies.
	files *policy.Client

	ingresses  assembly.Lazy[*ComputerIngress]
	journals   assembly.Lazy[*grant.Capability]
	connectors assembly.Lazy[*Connector]
	stops      assembly.Once[*stop.Capability]
}

// readPolicies reads the file policies over HOME and the running image; the
// Computer root is protected from them.
func (a *computerArea) readPolicies() (*policy.Client, error) {
	computer := a.stores.computer
	return policy.New(a.launch.Home, filesystem.ProtectedRoot(computer.Path, computer.Device, computer.Inode))
}

// ingress is the root's ingress over the opened Store and the started Chat.
func (a *computerArea) ingress() (*ComputerIngress, error) {
	return a.ingresses.Get(func() (*ComputerIngress, error) {
		return newComputerIngress(a.owned.computer().store, a.owned.chat().lifecycle, a.files, a.peer, a.launch.OwnerID, a.launch.ComputerID)
	})
}

func (a *computerArea) journal() (*grant.Capability, error) {
	return a.journals.Get(func() (*grant.Capability, error) {
		store := a.owned.computer().store
		return grant.New(grant.Deps{Store: access.NewPublication(func() access.Held { return store }),
			ProfileID: a.launch.Profile.ProfileID, Clock: access.Clock{}})
	})
}

// connector opens one backend log and binds both slots. Only ChatGPT has a launch policy.
func (a *computerArea) connector() (*Connector, error) {
	return a.connectors.Get(func() (*Connector, error) {
		journal, err := a.journal()
		if err != nil {
			return nil, err
		}
		launch := a.owned.launch
		dial, err := DialConnector(ConnectorMembers(launch.root, launch.fence))
		if err != nil {
			return nil, err
		}
		owners := a.owned.computer()
		shared := owners.ingress.connectorParts(a.lifetime, a.buildID, journal, access.Clock{})
		owners.log = a.stores.operationsLog(shared.Backend(), shared.Commands())
		owners.support = owners.supportOver(owners.log.Log)
		shared.Log, err = audit.Open(owners.log)
		if err != nil {
			shared.Log.Owner = owners.log
			_ = shared.Close(nil)
			return nil, err
		}
		deps := SlotDeps(identity.ChatGPT, connector.LaunchPolicy, &owners.confirmations, owners.store, owners.store, dial)
		link, err := NewConnectorSlot(shared, deps)
		if err != nil {
			_ = shared.Close(nil)
			return nil, err
		}
		owners.local, err = NewLocalConnector(shared, ConnectorMembers(launch.local, launch.fence))
		if err != nil {
			_ = shared.Close(link)
			return nil, err
		}
		owners.shared = shared
		return link, nil
	})
}

// NewLocalConnector binds the local client without launch authority or desktop ports.
func NewLocalConnector(shared *ConnectorParts, members socket.Sessions) (*Connector, error) {
	dial, err := DialConnector(members)
	if err != nil {
		return nil, err
	}
	return NewConnectorSlot(shared, SlotDeps(identity.ClaudeLocal, nil, nil, nil, nil, dial))
}

// stopOwner is the root-selected Go owner over the native boot reader. No
// renderer can construct a Stop admission; an unqualified empty host lifetime
// fails closed.
func (a *computerArea) stopOwner() *stop.Capability {
	return a.stops.Get(func() *stop.Capability {
		return stop.New(
			a.owned.computer().store, boot.New(), a.owned.computer().chatGPT.Service,
			stop.Scope{ProfileID: a.launch.Profile.ProfileID, OwnerID: a.launch.OwnerID,
				ComputerID: a.launch.ComputerID, BackendGeneration: a.peer.BackendGeneration,
				HostLifetimeID: a.launch.HostLifetimeID},
		)
	})
}

// newComputerIngress composes one backend's root and attaches its Chat. Owner
// Settings queries use a real current publication, independently of that Chat
// membership.
func newComputerIngress(store *access.Repo, chat *lifecycle.Capability, native client.Files, counterpart wire.Context, ownerID, computerID string) (*ComputerIngress, error) {
	if err := workspacerpc.Composable(counterpart, ownerID, computerID, store != nil, chat != nil, native != nil); err != nil {
		return nil, err
	}
	typed, err := TypedCalls()
	if err != nil {
		return nil, err
	}
	s := &ComputerIngress{typed: typed, store: store, continuity: store, native: native, approvals: systemclock.System{}, peer: counterpart, ownerID: ownerID, computerID: computerID}
	if err := s.compose(); err != nil {
		return nil, err
	}
	s.taskCurrentSource = TaskCurrentSource()
	err = intent.Attach(s.intents, IntentChat(conversation.New(chat), nil))
	if err != nil {
		return nil, err
	}
	return s, nil
}

// compose gives the root its locks and the owners that share them.
func (s *ComputerIngress) compose() (err error) {
	s.held = access.Root{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Store: func() access.Held { return s.store }, Native: func() client.Files { return s.native },
		Clock: func() clock.Clock { return access.Clock{} }, Approvals: func() peer.IntentClock { return s.approvals }, Identity: s.publicationIdentity, Claim: s.claim}
	s.root, s.claimSet, err = ComputerPublication(s.held)
	if err != nil {
		return err
	}
	s.published = publicationapi.New(s.root)
	s.browsing = Browsing(s.held, s.root)
	var route *execution.Holder
	s.intents, route, err = ComputerIntents(s.held, s.root, func() *claim.Capability { return s.claimSet })
	s.files = workspacesvc.New(workspacesvc.Deps{Clock: access.Clock{}, Route: route.Selected})
	return err
}

// ComputerPublication builds a root's publication service over the root's lock
// instances: effects serializes publication and admission IO, projection joins
// acknowledged time-only Store changes with Settings, and fence is the
// activation fence. The one claim set is gated by the state lock, so a poison
// and a claim stay one serialized decision.
func ComputerPublication(held access.Root) (root *publicationcap.Capability, claimSet *claim.Capability, err error) {
	root, err = publicationcap.New(publicationcap.Deps{Effects: held.Effects, Projection: held.Projection, Fence: held.Fence, State: held.State,
		Claims: func(state publicationcap.Gate, revoked func() bool) (_ func(string) error, err error) {
			claimSet, err = claim.New(claim.Deps{Gate: state, Revoked: revoked, Valid: envelope.ValidID, Unavailable: workspace.Unavailable})
			return held.Claim, err
		},
		Store: heldStore(held), Codec: connectorclient.Digest{}, Identity: held.Identity,
		Clock: held.Clock, Timers: systemclock.System{}, NewID: envelope.NewID, Unavailable: workspace.Unavailable,
		PublicationUnknown: publication.Unknown, Native: func() bool { return held.Native() != nil }})
	return root, claimSet, err
}

// heldStore adapts the Store the root holds when it is used.
func heldStore(held access.Root) access.Publication {
	return access.NewPublication(held.Store)
}

// The claim set records every consumed operation ID for this backend lifetime.
// Nothing is evicted and no count refuses a claim: an ID stays claimed until the
// process exits, so a late or lost reply can never mint replacement work. Each
// entry is only a fixed-size digest. A durable operation-ID
// record is deferred; a restart empties the set exactly as before. Connector
// Close, read-intent withdrawal and authority Deactivate claim like any other
// call: with no capacity to reach they need no reserve.
func (s *ComputerIngress) claim(operation string) error {
	_, err := s.claimSet.Claim(context.Background(), claim.ClaimCommand{OperationID: operation})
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
	return s.root.Freeze(ctx)
}

// ComputerIntents builds a root's read intent owner over the root's own effects
// and state gates, publication, claim set and Store, with the holder of
// the route that an admission installs inside its commit.
func ComputerIntents(held access.Root, root *publicationcap.Capability, claims func() *claim.Capability) (*intent.Service, *execution.Holder, error) {
	holder := execution.NewHolder(held.State, root.Unknown)
	intents, err := intent.New(intent.Deps{Effects: held.Effects, State: held.State, Root: root, Claim: held.Claim,
		ClaimAdmission: claim.AdmissionClaim(claims, root.AdmissionBarred),
		Store:          heldStore(held), Identity: held.Identity, Clock: access.Clock{}, Approvals: held.Approvals,
		NewID: envelope.NewID, ValidID: envelope.ValidID, Unavailable: workspace.Unavailable, Issue: execution.Issue,
		Route: execution.Admission(holder, func() repo.AccessRepository { return held.Store() }, held.Native, access.Clock{}, workspace.RouteFailure)})
	return intents, holder, err
}

// Methods registers everything once before Server.New copies the registry.
func (s *ComputerIngress) Methods() map[string]envelope.Method {
	return ComputerMethods(s.held, s.files, s.typed)
}

// ComputerMethods is the calls of the admitted route of a root. An approval is
// published and withdrawn in process only, by the settings' writer. The holder
// selects only a route minted by this root's known publication+actual admission;
// body IDs and the presence of a registered read capability create no authority.
func ComputerMethods(held access.Root, service *workspacesvc.Service, typed workspacerpc.Typed) map[string]envelope.Method {
	id := held.Identity()
	return workspacerpc.Serve(service).Methods(workspacerpc.Peer(id.ProfileID, id.BackendGeneration), typed, false)
}
