package container

import (
	"context"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	browsecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/browse"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	ownercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	stopcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/stop"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerpublicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	taskpublicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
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
	held accessrepo.Root
	root *publicationcap.Capability
	// published is the one contract a neighbor reads root through.
	published *computerpublicationpeer.Server
	// browsing reads the approved folders of this root.
	browsing *browsecap.Capability
	// The interface keeps the root joins testable at the native storage
	// boundary. Public construction still takes the concrete qualified Store;
	// it cannot select a weaker authority owner.
	store accessrepo.Held
	// continuity is the same Store's record of folder changes.
	continuity        repoport.ContinuityCustody
	stopOwner         *stopcap.Capability
	intents           *intentsvc.Service // read intents over the root's gates
	native            clientport.Files
	approvals         peerport.IntentClock // of the account approvals
	peer              wire.Context
	ownerID           string
	computerID        string
	claimSet          *claimcap.Capability // claim set of this lifetime over the state lock
	files             *workspacesvc.Service
	typed             workspacerpc.Typed // the calls of the typed contract
	taskCurrentSource taskpublicationpeer.Resolver
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *ownercap.Capability
	processes capabilityport.ShellSelection
	handoff   handoffsvc.Deps
}

// newComputerIngress composes one backend's root and attaches its Chat. Owner
// Settings queries use a real current publication, independently of that Chat
// membership.
func newComputerIngress(store *accessrepo.Repo, chat *lifecyclecap.Capability, native clientport.Files, counterpart wire.Context, ownerID, computerID string) (*ComputerIngress, error) {
	if err := workspacerpc.Composable(counterpart, ownerID, computerID, store != nil, chat != nil, native != nil); err != nil {
		return nil, err
	}
	typed, err := TypedCalls()
	if err != nil {
		return nil, err
	}
	s := &ComputerIngress{
		typed:      typed,
		store:      store,
		continuity: store,
		native:     native,
		approvals:  systemclock.System{},
		peer:       counterpart,
		ownerID:    ownerID,
		computerID: computerID,
	}
	if err := s.compose(); err != nil {
		return nil, err
	}
	s.taskCurrentSource = TaskCurrentSource()
	err = intentsvc.Attach(s.intents, IntentChat(conversationpeer.New(chat), nil))
	if err != nil {
		return nil, err
	}
	return s, nil
}

// compose gives the root its locks and the owners that share them.
func (s *ComputerIngress) compose() (err error) {
	s.held = accessrepo.Root{
		Effects:    &sync.Mutex{},
		Projection: &sync.RWMutex{},
		Fence:      &sync.Mutex{},
		State:      &sync.Mutex{},
		Store:      func() accessrepo.Held { return s.store },
		Native:     func() clientport.Files { return s.native },
		Clock:      func() clock.Clock { return accessrepo.Clock{} },
		Approvals:  func() peerport.IntentClock { return s.approvals },
		Identity:   s.publicationIdentity,
		Claim:      s.claim,
	}
	s.root, s.claimSet, err = ComputerPublication(s.held)
	if err != nil {
		return err
	}
	s.published = computerpublicationpeer.New(s.root)
	s.browsing = Browsing(s.held, s.root)
	var route *executioncap.Holder
	s.intents, route, err = ComputerIntents(s.held, s.root, func() *claimcap.Capability { return s.claimSet })
	s.files = workspacesvc.New(workspacesvc.Deps{
		Clock: accessrepo.Clock{},
		Route: route.Selected,
	})
	return err
}

// ComputerPublication builds a root's publication service over the root's lock
// instances: effects serializes publication and admission IO, projection joins
// acknowledged time-only Store changes with Settings, and fence is the
// activation fence. The one claim set is gated by the state lock, so a poison
// and a claim stay one serialized decision.
func ComputerPublication(held accessrepo.Root) (root *publicationcap.Capability, claimSet *claimcap.Capability, err error) {
	root, err = publicationcap.New(publicationcap.Deps{
		Effects:    held.Effects,
		Projection: held.Projection,
		Fence:      held.Fence,
		State:      held.State,
		Claims: func(state publicationcap.Gate, revoked func() bool) (_ func(string) error, err error) {
			claimSet, err = claimcap.New(claimcap.Deps{
				Gate:        state,
				Revoked:     revoked,
				Valid:       envelope.ValidID,
				Unavailable: workspace.Unavailable,
			})
			return held.Claim, err
		},
		Store:              heldStore(held),
		Codec:              connectorclient.Digest{},
		Identity:           held.Identity,
		Clock:              held.Clock,
		Timers:             systemclock.System{},
		NewID:              envelope.NewID,
		Unavailable:        workspace.Unavailable,
		PublicationUnknown: publication.Unknown,
		Native:             func() bool { return held.Native() != nil },
	})
	return root, claimSet, err
}

// heldStore adapts the Store the root holds when it is used.
func heldStore(held accessrepo.Root) accessrepo.Publication {
	return accessrepo.NewPublication(held.Store)
}

// The claim set records every consumed operation ID for this backend lifetime.
// Nothing is evicted and no count refuses a claim: an ID stays claimed until the
// process exits, so a late or lost reply can never mint replacement work. Each
// entry is only a fixed-size digest. A durable operation-ID
// record is deferred; a restart empties the set exactly as before. Connector
// Close, read-intent withdrawal and authority Deactivate claim like any other
// call: with no capacity to reach they need no reserve.
func (s *ComputerIngress) claim(operation string) error {
	_, err := s.claimSet.Claim(context.Background(), claimcap.ClaimCommand{OperationID: operation})
	return err
}

// publicationIdentity is the root identity a publication belongs to.
func (s *ComputerIngress) publicationIdentity() authority.PublicationIdentity {
	return authority.PublicationIdentity{
		ProfileID:         s.peer.ProfileId,
		BackendGeneration: s.peer.BackendGeneration,
		OwnerID:           s.ownerID,
		ComputerID:        s.computerID,
	}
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
func ComputerIntents(held accessrepo.Root, root *publicationcap.Capability, claims func() *claimcap.Capability) (*intentsvc.Service, *executioncap.Holder, error) {
	holder := executioncap.NewHolder(held.State, root.Unknown)
	intents, err := intentsvc.New(intentsvc.Deps{
		Effects:        held.Effects,
		State:          held.State,
		Root:           root,
		Claim:          held.Claim,
		ClaimAdmission: claimcap.AdmissionClaim(claims, root.AdmissionBarred),
		Store:          heldStore(held),
		Identity:       held.Identity,
		Clock:          accessrepo.Clock{},
		Approvals:      held.Approvals,
		NewID:          envelope.NewID,
		ValidID:        envelope.ValidID,
		Unavailable:    workspace.Unavailable,
		Issue:          executioncap.Issue,
		Route:          executioncap.Admission(holder, func() repoport.AccessRepository { return held.Store() }, held.Native, accessrepo.Clock{}, workspace.RouteFailure),
	})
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
func ComputerMethods(held accessrepo.Root, service *workspacesvc.Service, typed workspacerpc.Typed) map[string]envelope.Method {
	id := held.Identity()
	return workspacerpc.Serve(service).Methods(workspacerpc.Peer(id.ProfileID, id.BackendGeneration), typed, false)
}
