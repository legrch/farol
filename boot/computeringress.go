package boot

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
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
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	intentdesktop "github.com/legrch/farol/modules/computer/desktop/intent"
	relaydesktop "github.com/legrch/farol/modules/computer/desktop/relay"
	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	intentpeer "github.com/legrch/farol/modules/computer/infra/peer/intent"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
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
	route               *ComputerRoute
	taskCurrentSource   taskpublication.Resolver
}

// taskSelection is the Task selection a publication carries: the Codex
// authority and the optional read pair. The publication service keeps it
// opaque (until the Task peer replaces it, P10e); the Computer active bit
// and the journal and publication revisions are not its identity.
type taskSelection struct {
	codex *codexclient.AuthoritySnapshot
	read  *wire.TaskCodexReadSelection
}

// selectionOf is the Task selection a publication record carries, empty
// without a record. The selection is never mutated after Publish.
func selectionOf(known *publication.Known) taskSelection {
	if known == nil {
		return taskSelection{}
	}
	if selection, ok := known.Task.(*taskSelection); ok && selection != nil {
		return *selection
	}
	return taskSelection{}
}

func NewComputerIngress(store *accessrepo.Store, chat *chatlifecycle.Service, native *filesystem.Workspace, peer wire.Context, ownerID, computerID string) (*ComputerIngress, error) {
	if native == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return newComputerIngress(store, chat, native, peer, ownerID, computerID)
}

func newComputerIngress(store *accessrepo.Store, chat *chatlifecycle.Service, native computerport.Workspace, peer wire.Context, ownerID, computerID string) (*ComputerIngress, error) {
	if chat == nil {
		return nil, workspacect.StoreUnavailable()
	}
	owner, err := newOwnerIngress(store, native, peer, ownerID, computerID)
	if err != nil {
		return nil, err
	}
	owner.taskCurrentSource = newTaskCurrentSource()
	_, err = owner.intents.Attach(context.Background(), intentsvc.AttachCommand{Chat: intentChat(conversation.New(chat), nil)})
	if err != nil {
		return nil, err
	}
	return owner, nil
}

// Owner Settings queries use a real current publication, independently of Chat
// membership. Only full composition attaches Chat and Task selection here.
func newOwnerIngress(store *accessrepo.Store, native computerport.Workspace, peer wire.Context, ownerID, computerID string) (*ComputerIngress, error) {
	if store == nil || native == nil || !desktop.ValidID(ownerID) || !desktop.ValidID(computerID) || desktop.ValidateValue("Context", peer) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	continuityOwner, err := continuitysvc.New(store)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	owner := &ComputerIngress{store: store, continuityOwner: continuityOwner, native: native, peer: peer, ownerID: ownerID, computerID: computerID}
	owner.root, err = computerRoot(owner)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	owner.intents, err = computerIntents(owner)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return owner, nil
}

func (s *ComputerIngress) poison() {
	_, _ = s.root.Poison(context.Background(), publication.PoisonCommand{})
}
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*wire.ComputerAuthorityDeactivateResponse, error) {
	out, e := s.root.Deactivate(ctx, publication.DeactivateCommand{OperationID: operation})
	if e != nil {
		return nil, e
	}
	return &wire.ComputerAuthorityDeactivateResponse{Fence: strconv.FormatUint(out.Fence, 10), StoreRevision: strconv.FormatUint(out.StoreRevision, 10)}, nil
}

// freezeForRetirement joins the original publication/admission work under
// its existing effects gate. Closure is permanent even if withdrawal or later
// capture fails.
func (s *ComputerIngress) freezeForRetirement(ctx context.Context) error {
	if s == nil {
		return workspacect.StoreUnavailable()
	}
	_, err := s.root.Freeze(ctx, publication.FreezeCommand{})
	return err
}

// withdrawForContinuity is an INTERNAL boot-only native effect; the trusted
// migration.Owner reaches it after consuming its one-shot admission. No
// desktop method is registered.
func (s *ComputerIngress) withdrawForContinuity(ctx context.Context, original string, planned journal.Receipt) (journal.Receipt, error) {
	if s == nil {
		return journal.Receipt{}, workspacect.StoreUnavailable()
	}
	out, err := s.root.WithdrawForContinuity(ctx, publication.WithdrawForContinuityCommand{Original: original, Planned: planned})
	if err != nil {
		return journal.Receipt{}, err
	}
	return out.Receipt, nil
}
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
	out, e := s.root.Publish(ctx, publication.PublishCommand{OperationID: operation, Prepare: func(ctx context.Context) (*publication.Prepared, error) {
		return s.preparePublication(ctx, in)
	}})
	if e != nil {
		return nil, e
	}
	receipt := connectordesktop.PublicationToWire(out.Publication)
	return &receipt, nil
}

// preparePublication validates and parses one publication request under the
// effects gate, in its original order: the wire value, the approval, the
// Task source and its read pair.
func (s *ComputerIngress) preparePublication(ctx context.Context, in wire.ComputerAuthorityPublishRequest) (*publication.Prepared, error) {
	if desktop.ValidateValue("ComputerAuthorityPublishRequest", in) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	approval, e := settingsdesktop.ParseApproval(in.Approval, s.ownerID, s.computerID)
	if e != nil {
		return nil, e
	}
	source, read, e := taskpublication.Derive(ctx, s.taskCurrentSource, in.TaskCurrentSettings)
	if e != nil {
		return nil, e
	}
	joined, currentTaskRead, e := taskpublication.Join(ctx, source, read, s.peer.ProfileId, publishedGrant(approval))
	if e != nil {
		return nil, e
	}
	return &publication.Prepared{Approval: approval, Task: &taskSelection{codex: codexclient.Published(joined), read: currentTaskRead}, Fence: in.Fence,
		ExpectedRevision: in.ExpectedStoreRevision, SettingsRevision: in.SettingsRevision,
		Renewable: in.RenewableOwnerConsent != nil && *in.RenewableOwnerConsent}, nil
}

// publicationUnknown is the outcome of a publication whose Store effect may
// have happened.
func publicationUnknown() error { return fmt.Errorf("COMPUTER_PUBLICATION_UNKNOWN") }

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
func (s *ComputerIngress) selectedRoute() (*ComputerRoute, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unknown() || s.route == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return s.route, nil
}
