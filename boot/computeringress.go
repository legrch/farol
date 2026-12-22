package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"sync"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatport "github.com/legrch/farol/modules/chat/app/port"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	continuitysvc "github.com/legrch/farol/modules/computer/app/services/continuity"
	execution "github.com/legrch/farol/modules/computer/app/services/execution"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/computer/infra/filesystem"
	admissionpeer "github.com/legrch/farol/modules/computer/infra/peer/admission"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/transport/desktop"
)

// ComputerIngress belongs to trusted root composition. It never restores live
// membership from history, an operation body or approval. Publication and actual
// Chat admission are separate one-shot effects. The first slice admits only fresh
// ordinary list/read intents; it performs no browser/provider dispatch.
//
// The root's four locks are constructed once here and injected into the
// publication service, which owns the fence, the uncertainty and the
// retirement they guard (see its lock order). Boot borrows the same
// instances for the state it still keeps: the publication record, the
// renewal scope, the route and the read intents.
type ComputerIngress struct {
	effects            sync.Mutex   // serializes publication/admission IO, never current guards
	approvalProjection sync.RWMutex // joins acknowledged time-only Store changes with Settings
	mu                 sync.Mutex   // root state; the claim set's gate
	guard              struct {
		mu sync.Mutex // the activation fence
	}
	root                *publication.Service
	store               computerIngressStore
	stopOwner           *connectorsvc.OriginalStopOwner
	checkOwner          *connectorsvc.ConnectionCheckOwner
	continuityOwner     *continuitysvc.Service
	chat                *chatlifecycle.Service
	readFacade          *conversation.Facade
	conversations       *ChatIngress
	readIntents         map[string]*capturedReadIntent
	native              computerport.Workspace
	clock               computerport.Clock
	accountClock        chatport.AccountClock
	peer                wire.Context
	ownerID, computerID string
	operations          *operationsvc.Service // claim set of this lifetime over mu
	tasks               map[string]bool
	turns               map[string]bool
	publication         *knownComputerPublication
	renewal             *connectorRenewalScope
	route               *ComputerRoute
	taskCurrentSource   taskCurrentSourceResolver
}
type knownComputerPublication struct {
	receipt       wire.ComputerAuthorityPublication
	approval      authority.Approval
	taskCodex     *codexclient.AuthoritySnapshot
	taskCodexRead *wire.TaskCodexReadSelection
	// Constructor-selected standing consent, valid only while the original
	// Settings publication/withdrawal and exact host guards remain current.
	renewable       bool
	currentApproval *authority.Approval
	refreshCount    uint64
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
	owner.chat, owner.taskCurrentSource = chat, newTaskCurrentSource()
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
	owner := &ComputerIngress{store: store, continuityOwner: continuityOwner, native: native, peer: peer, ownerID: ownerID, computerID: computerID, tasks: make(map[string]bool), turns: make(map[string]bool)}
	owner.root, err = computerRoot(owner)
	if err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return owner, nil
}

// continuitySnapshot is the exact-original-intent read of a continuity
// withdrawal. Ordinary Deactivate is unusable with a pending WAL: its
// Store.Status refuses. A Store without the protected read refuses.
func (s *ComputerIngress) continuitySnapshot(ctx context.Context, original string, phase journal.Phase, planned journal.Receipt) (computerport.ApprovalStatus, error) {
	store, ok := s.store.(interface {
		TransitionEffectSnapshot(context.Context, string, journal.Phase, journal.Receipt) (accessrepo.Status, error)
	})
	if !ok {
		return computerport.ApprovalStatus{}, workspacect.StoreUnavailable()
	}
	status, err := store.TransitionEffectSnapshot(ctx, original, phase, planned)
	return computerport.ApprovalStatus{Revision: status.Revision, Generation: status.Generation, ApprovalPresent: status.ApprovalPresent}, err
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
	s.effects.Lock()
	defer s.effects.Unlock()
	if s.retiring() || ctx == nil || ctx.Err() != nil || desktop.ValidateValue("ComputerAuthorityPublishRequest", in) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	approval, e := parseDesktopApproval(in.Approval, s.ownerID, s.computerID)
	if e != nil {
		return nil, e
	}
	source, read, e := s.deriveTaskCurrentSource(ctx, in.TaskCurrentSettings)
	if e != nil {
		return nil, e
	}
	currentTask, e := s.parsePublishedCodex(source, approval)
	if e != nil {
		return nil, e
	}
	currentTaskRead, e := s.parsePublishedCodexRead(read, currentTask)
	if e != nil {
		return nil, e
	}
	fence, e := strconv.ParseUint(in.Fence, 10, 64)
	if e != nil {
		return nil, e
	}
	revision, e := strconv.ParseUint(in.ExpectedStoreRevision, 10, 64)
	if e != nil {
		return nil, e
	}
	if !s.inactive(fence) {
		return nil, workspacect.StoreUnavailable()
	}
	s.mu.Lock()
	republished := s.publication != nil && s.publication.receipt.Fence == in.Fence
	s.mu.Unlock()
	if republished {
		return nil, workspacect.StoreUnavailable()
	}
	if e := s.claim(operation); e != nil {
		return nil, e
	}
	if e := s.store.UpdateApproval(ctx, revision, approval); e != nil {
		if accessrepo.OutcomeUnknown(e) {
			s.poison()
		}
		return nil, e
	}
	status, e := s.store.Status(ctx)
	if e != nil || revision == math.MaxUint64 || status.Revision != revision+1 || status.Generation != approval.Generation || !status.ApprovalPresent || ctx.Err() != nil {
		s.poison()
		return nil, fmt.Errorf("COMPUTER_PUBLICATION_UNKNOWN")
	}
	digest, e := json.Marshal(approval)
	if e != nil {
		s.poison()
		return nil, e
	}
	h := sha256.Sum256(digest)
	receipt := wire.ComputerAuthorityPublication{Fence: in.Fence, StoreRevision: strconv.FormatUint(status.Revision, 10), SettingsRevision: in.SettingsRevision, Generation: strconv.FormatUint(approval.Generation, 10), ApprovalDigest: hex.EncodeToString(h[:]), PublishOperationId: operation}
	known := &knownComputerPublication{receipt: receipt, approval: approval.Clone(), taskCodex: currentTask, taskCodexRead: currentTaskRead, renewable: in.RenewableOwnerConsent != nil && *in.RenewableOwnerConsent}
	e = s.commit(fence, false, func() { s.publication = known })
	if e != nil {
		return nil, fmt.Errorf("COMPUTER_PUBLICATION_UNKNOWN")
	}
	return &receipt, nil
}
func (s *ComputerIngress) Admit(ctx context.Context, operation string, in wire.ChatComputerAdmissionRequest) (*wire.ChatComputerAdmissionResponse, error) {
	s.effects.Lock()
	defer s.effects.Unlock()
	if s.chat == nil || s.retiring() || ctx == nil || ctx.Err() != nil || desktop.ValidateValue("ChatComputerAdmissionRequest", in) != nil || !desktop.ValidID(in.SessionId) || !desktop.ValidID(in.TaskId) || !desktop.ValidID(in.TurnId) {
		return nil, workspacect.StoreUnavailable()
	}
	s.mu.Lock()
	publication := s.publication
	duplicate := s.tasks[in.TaskId] || s.turns[in.TurnId]
	s.mu.Unlock()
	if publication == nil || publication.receipt != in.Publication || duplicate {
		return nil, workspacect.StoreUnavailable()
	}
	fence, _ := strconv.ParseUint(in.Publication.Fence, 10, 64)
	revision, _ := strconv.ParseUint(in.Publication.StoreRevision, 10, 64)
	if !s.inactive(fence) {
		return nil, workspacect.StoreUnavailable()
	}
	policy, e := readIntentPolicy(publication.approval, in.WorkspaceIds)
	if e != nil {
		return nil, e
	}
	participantID, e := desktop.NewID()
	if e != nil {
		return nil, e
	}
	authorityID, e := desktop.NewID()
	if e != nil {
		return nil, e
	}
	// Validate the current native publication and the complete narrowed grant
	// before the first Chat journal effect. A stale/expired proposal must not
	// create a stranded live Chat membership. Store.Admit rechecks at commit.
	statusBefore, e := s.store.Status(ctx)
	if e != nil || !statusBefore.ApprovalPresent || statusBefore.Revision != revision || statusBefore.Generation != publication.approval.Generation {
		return nil, workspacect.StoreUnavailable()
	}
	admission := authority.Admission{Identity: authority.Identity{OwnerID: s.ownerID, SessionID: in.SessionId, TaskID: in.TaskId, TaskEpoch: 1}, AuthorityID: authorityID, ComputerID: s.computerID, ComputerGeneration: publication.approval.Generation, Policy: policy}
	if _, e := authority.Derive(publication.approval, admission, (accessrepo.Clock{}).Now()); e != nil {
		return nil, e
	}
	if e := s.claim(operation); e != nil {
		return nil, e
	}
	s.mu.Lock()
	s.tasks[in.TaskId] = true
	s.turns[in.TurnId] = true
	s.mu.Unlock()
	binding := conversation.Binding{ProfileID: s.peer.ProfileId, BackendGeneration: s.peer.BackendGeneration, OwnerID: s.ownerID, SessionID: in.SessionId, TaskID: in.TaskId, TaskEpoch: 1, ParticipantID: participantID, TurnID: in.TurnId, OperationID: operation, TurnGeneration: 1}
	// Epoch/generation1 belong ONLY to a newly recorded Task/Turn. They are never
	// derived from Computer generation, a restored ProductTask or startup metadata.
	raw, _ := json.Marshal(in)
	digest := sha256.Sum256(raw)
	if s.readFacade == nil {
		s.readFacade = conversation.New(s.chat)
	}
	if s.readIntents == nil {
		s.readIntents = make(map[string]*capturedReadIntent)
	}
	handle, e := s.readFacade.AdmitReadIntent(ctx, binding, hex.EncodeToString(digest[:]))
	if e != nil || handle == nil {
		s.poison()
		return nil, fmt.Errorf("CHAT_ADMISSION_UNKNOWN")
	}
	if !s.inactive(fence) || ctx.Err() != nil {
		s.poison()
		return nil, fmt.Errorf("CHAT_ADMISSION_UNKNOWN")
	}
	// Retain the actual owner before further Computer IO. An uncertain later
	// boundary remains captured and poisoned; it cannot become a fresh admission.
	captured := &capturedReadIntent{owner: handle, binding: binding, fence: fence}
	s.readIntents[operation] = captured
	admitted, e := handle.Current()
	if e != nil {
		s.poison()
		return nil, e
	}
	participant, e := s.store.Admit(ctx, revision, admission, authority.ParticipantAdmission{ParticipantID: binding.ParticipantID, Role: authority.Main, MutationOwnership: authority.NoOwnership})
	if e != nil || participant == nil || ctx.Err() != nil {
		s.poison()
		return nil, fmt.Errorf("COMPUTER_ADMISSION_UNKNOWN")
	}
	current, e := admissionpeer.NewChat(admitted)
	if e != nil {
		s.poison()
		return nil, e
	}
	guarded := s.admission(fence, current)
	route, e := computerRoute(s.store, guarded, execution.Ceiling{Participant: *participant, Approval: publication.approval}, s.native, accessrepo.Clock{})
	if e != nil {
		s.poison()
		return nil, e
	}
	status, e := s.store.Status(ctx)
	if e != nil || revision == math.MaxUint64 || status.Revision != revision+1 || ctx.Err() != nil {
		s.poison()
		return nil, fmt.Errorf("COMPUTER_ADMISSION_UNKNOWN")
	}
	response := wire.ChatComputerAdmissionResponse{OwnerId: binding.OwnerID, SessionId: binding.SessionID, TaskId: binding.TaskID, TaskEpoch: "1", ParticipantId: binding.ParticipantID, TurnId: binding.TurnID, Generation: "1", AdmissionOperationId: operation, StoreRevision: strconv.FormatUint(status.Revision, 10)}
	// The route and the retained capture are installed with the fence held,
	// before it activates; a crossed fence installs nothing and is unknown.
	e = s.commit(fence, true, func() {
		s.route = route
		retained := response
		captured.admission = &retained
		captured.route = route
		captured.access, captured.activation = s.store, s
		captured.seal = execution.Ceiling{Participant: participant.Clone(), Approval: publication.approval.Clone()}
	})
	if e != nil {
		return nil, fmt.Errorf("COMPUTER_ADMISSION_UNKNOWN")
	}
	return &response, nil
}
func readIntentPolicy(a authority.Approval, ids []string) (authority.Policy, error) {
	hasList, hasRead := false, false
	for _, capability := range a.Capabilities {
		hasList = hasList || capability == authority.List
		hasRead = hasRead || capability == authority.Read
	}
	if !hasList || !hasRead || len(ids) < 1 || len(ids) > 32 {
		return authority.Policy{}, workspacect.StoreUnavailable()
	}
	policy := authority.Policy{FilePolicy: a.FilePolicy, Capabilities: []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: a.ExpiresAt}
	selected := make(map[string]bool)
	for _, id := range ids {
		if !desktop.ValidID(id) || selected[id] {
			return authority.Policy{}, workspacect.StoreUnavailable()
		}
		selected[id] = true
		found := false
		for _, w := range a.Workspaces {
			if w.WorkspaceID == id {
				policy.Workspaces = append(policy.Workspaces, authority.Scope{WorkspaceID: id, Root: w.Root, Mode: authority.Subtree, Access: authority.ReadAccess})
				found = true
				break
			}
		}
		if !found {
			return authority.Policy{}, workspacect.StoreUnavailable()
		}
	}
	for _, e := range a.ExcludedPaths {
		if selected[e.WorkspaceID] {
			policy.ExcludedPaths = append(policy.ExcludedPaths, e)
		}
	}
	return policy, nil
}
func (s *ComputerIngress) selectedRoute() (*ComputerRoute, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unknown() || s.route == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return s.route, nil
}
