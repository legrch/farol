package intent

import (
	"context"
	"errors"
	"math"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// AdmitIntentCommand asks for one preview of a fresh Task and Turn. Digest is that of
// the whole request.
type AdmitIntentCommand struct {
	OperationID  string
	Publication  identity.Publication
	SessionID    string
	TaskID       string
	TurnID       string
	WorkspaceIDs []string
	Digest       string
}

// AdmitIntentResult is the receipt of a committed admission.
type AdmitIntentResult struct {
	Receipt intent.Receipt
}

// AdmitIntent admits one preview: after every refusal that needs no effect it claims
// the operation, consumes the Task and Turn IDs, admits in Chat, then in the
// Store, and publishes the route, receipt and ceiling together at the fence it
// started from. Whatever stops it before Chat is asked, except the claim, is
// refused. A failure after that leaves the outcome unknown and the root closed.
func (s *Service) AdmitIntent(ctx context.Context, cmd AdmitIntentCommand) (*AdmitIntentResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	proposed, err := s.propose(ctx, cmd)
	if err != nil {
		return nil, refused(err)
	}
	fence, revision, named := proposed.fence, proposed.revision, proposed.identity
	approval, admission, participantID := proposed.approval, proposed.admission, proposed.participantID
	if s.deps.Root.Withdrawing() {
		return nil, refused(workspace.Unavailable())
	}
	allowed, err := s.deps.ClaimAdmission.AdmitOperation(cmd.OperationID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, refused(workspace.Unavailable())
	}
	// A withdrawal that does not wait for this admission may have come since the
	// checks: nothing was sent yet.
	if !s.deps.Root.Inactive(fence) {
		return nil, refused(workspace.Unavailable())
	}
	s.deps.State.Lock()
	s.tasks[cmd.TaskID] = true
	s.turns[cmd.TurnID] = true
	s.deps.State.Unlock()
	// Epoch and generation 1 belong only to a newly recorded Task and Turn. They
	// are never derived from the Computer generation, a restored ProductTask or
	// startup metadata.
	binding := intent.Binding{
		ProfileID:         named.ProfileID,
		BackendGeneration: named.BackendGeneration,
		OwnerID:           named.OwnerID,
		SessionID:         cmd.SessionID,
		TaskID:            cmd.TaskID,
		TaskEpoch:         1,
		ParticipantID:     participantID,
		TurnID:            cmd.TurnID,
		OperationID:       cmd.OperationID,
		TurnGeneration:    1,
	}
	chat := s.chat
	if s.shared != nil {
		chat = s.shared
	}
	owner, err := chat.Admit(ctx, peerport.AdmitParams{
		Binding: binding,
		Digest:  cmd.Digest,
	})
	if err != nil || owner == nil || !s.deps.Root.Inactive(fence) || ctx.Err() != nil {
		s.deps.Root.Poison()
		return nil, errChatAdmissionUnknown
	}
	// Retain the actual owner before further Computer IO. An uncertain later
	// boundary remains captured and poisoned; it cannot become a fresh admission.
	c := &preview{
		owner:   owner,
		binding: binding,
		fence:   fence,
	}
	s.captured[cmd.OperationID] = c
	admitted, err := owner.Current()
	if err != nil {
		s.deps.Root.Poison()
		return nil, err
	}
	participant, err := s.deps.Store.AdmitParticipant(ctx, repoport.AdmitParticipantParams{
		Revision:  revision,
		Admission: admission,
		Participant: authority.ParticipantAdmission{
			ParticipantID:     binding.ParticipantID,
			Role:              authority.Main,
			MutationOwnership: authority.NoOwnership,
		},
	})
	if err != nil || participant == nil || ctx.Err() != nil {
		s.deps.Root.Poison()
		return nil, errAdmissionUnknown
	}
	route, err := s.deps.Execution.Route(capabilityport.ComposeParams{
		Current: s.deps.Root.Admission(capabilityport.AdmissionParams{
			Fence:   fence,
			Current: admitted,
		}),
		Participant: *participant,
		Approval:    approval,
	})
	if err != nil {
		s.deps.Root.Poison()
		return nil, err
	}
	after, err := s.deps.Store.ReadApprovalStatus(ctx)
	if err != nil || revision == math.MaxUint64 || after.Revision != revision+1 || ctx.Err() != nil {
		s.deps.Root.Poison()
		return nil, errAdmissionUnknown
	}
	receipt := intent.Receipt{
		OwnerID:       binding.OwnerID,
		SessionID:     binding.SessionID,
		TaskID:        binding.TaskID,
		TaskEpoch:     "1",
		ParticipantID: binding.ParticipantID,
		TurnID:        binding.TurnID,
		Generation:    "1",
		OperationID:   cmd.OperationID,
		StoreRevision: strconv.FormatUint(after.Revision, 10),
	}
	// The route and the retained capture are installed with the fence held,
	// before it activates; a crossed fence installs nothing and is unknown.
	err = s.deps.Root.Commit(capabilityport.CommitParams{
		Fence:    fence,
		Activate: true,
		Install: func() {
			route.Install()
			retained := receipt
			c.admission = &retained
			c.issuer, c.clock = route.Issuer, route.Clock
			c.access, c.activation, c.execution = route.Access, s.deps.Root, s.deps.Execution
			c.seal = seal{
				participant: participant.Clone(),
				approval:    approval.Clone(),
			}
		},
	})
	if err != nil {
		return nil, errAdmissionUnknown
	}
	return &AdmitIntentResult{Receipt: receipt}, nil
}

// refused is the refusal of an admission that claimed nothing, and so changed
// nothing. cause stays reachable through errors.Is and errors.As.
func refused(cause error) error {
	return failure.Wrap(failure.Refused, "COMPUTER_ADMISSION_REFUSED", cause)
}

var (
	errChatAdmissionUnknown = errors.New("CHAT_ADMISSION_UNKNOWN")
	errAdmissionUnknown     = errors.New("COMPUTER_ADMISSION_UNKNOWN")
)

// proposal is an admission that passed every check made before the claim.
type proposal struct {
	fence         uint64
	revision      uint64
	identity      authority.PublicationIdentity
	approval      authority.Approval
	admission     authority.Admission
	participantID string
}

// propose makes every check that precedes the claim. None of them writes, so
// whatever it reports refused an admission that changed nothing. The caller
// holds Effects.
func (s *Service) propose(ctx context.Context, cmd AdmitIntentCommand) (*proposal, error) {
	if s.chat == nil || s.deps.Root.Retiring() || ctx == nil || ctx.Err() != nil {
		return nil, workspace.Unavailable()
	}
	s.deps.State.Lock()
	known := s.deps.Root.Known()
	duplicate := s.tasks[cmd.TaskID] || s.turns[cmd.TurnID]
	s.deps.State.Unlock()
	if known == nil || known.Publication != cmd.Publication || duplicate {
		return nil, workspace.Unavailable()
	}
	approval := known.Approval
	fence, _ := strconv.ParseUint(cmd.Publication.Fence, 10, 64)
	revision, _ := strconv.ParseUint(cmd.Publication.StoreRevision, 10, 64)
	if !s.deps.Root.Inactive(fence) {
		return nil, workspace.Unavailable()
	}
	policy, ok := authority.ReadOnly(approval, cmd.WorkspaceIDs, identity.OperationID)
	if !ok {
		return nil, workspace.Unavailable()
	}
	participantID, err := s.deps.IDs.NewID()
	if err != nil {
		return nil, err
	}
	authorityID, err := s.deps.IDs.NewID()
	if err != nil {
		return nil, err
	}
	// Validate the current native publication and the complete narrowed grant
	// before the first Chat journal effect. A stale/expired proposal must not
	// create a stranded live Chat membership. Store.Admit rechecks at commit.
	before, err := s.deps.Store.ReadApprovalStatus(ctx)
	if err != nil || !before.ApprovalPresent || before.Revision != revision || before.Generation != approval.Generation {
		return nil, workspace.Unavailable()
	}
	named := s.deps.Identity.PublicationIdentity()
	admission := authority.Admission{
		Identity: authority.Identity{
			OwnerID:   named.OwnerID,
			SessionID: cmd.SessionID,
			TaskID:    cmd.TaskID,
			TaskEpoch: 1,
		},
		AuthorityID:        authorityID,
		ComputerID:         named.ComputerID,
		ComputerGeneration: approval.Generation,
		Policy:             policy,
	}
	if _, err := authority.Derive(approval, admission, s.deps.Clock.Now()); err != nil {
		return nil, err
	}
	return &proposal{
		fence:         fence,
		revision:      revision,
		identity:      named,
		approval:      approval,
		admission:     admission,
		participantID: participantID,
	}, nil
}
