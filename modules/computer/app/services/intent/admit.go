package intent

import (
	"context"
	"errors"
	"math"
	"strconv"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// Refused is the refusal of an admission that claimed nothing, and so changed
// nothing. cause stays reachable through errors.Is and errors.As.
func Refused(cause error) error {
	return failure.Wrap(failure.Refused, "COMPUTER_ADMISSION_REFUSED", cause)
}

var (
	errChatAdmissionUnknown = errors.New("CHAT_ADMISSION_UNKNOWN")
	errAdmissionUnknown     = errors.New("COMPUTER_ADMISSION_UNKNOWN")
)

// AdmitCommand asks for one preview of a fresh Task and Turn. Invalid reports a
// request the wire refused; Digest is that of the whole request.
type AdmitCommand struct {
	OperationID               string
	Invalid                   bool
	Publication               connector.Publication
	SessionID, TaskID, TurnID string
	WorkspaceIDs              []string
	Digest                    string
}

// AdmitResult is the receipt of a committed admission.
type AdmitResult struct{ Receipt peer.IntentReceipt }

// Admit admits one preview: after every refusal that needs no effect it claims
// the operation, consumes the Task and Turn IDs, admits in Chat, then in the
// Store, and publishes the route, receipt and ceiling together at the fence it
// started from. Whatever stops it before Chat is asked, except the claim, is
// Refused. A failure after that leaves the outcome unknown and the root closed.
func (s *Service) Admit(ctx context.Context, cmd AdmitCommand) (*AdmitResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	proposed, err := s.propose(ctx, cmd)
	if err != nil {
		return nil, Refused(err)
	}
	fence, revision, identity := proposed.fence, proposed.revision, proposed.identity
	approval, admission, participantID := proposed.approval, proposed.admission, proposed.participantID
	if s.deps.Root.Withdrawing() {
		return nil, Refused(s.deps.Unavailable())
	}
	if err := s.deps.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	// A withdrawal that does not wait for this admission may have come since the
	// checks: nothing was sent yet.
	if !s.deps.Root.Inactive(fence) {
		return nil, Refused(s.deps.Unavailable())
	}
	s.deps.State.Lock()
	s.tasks[cmd.TaskID] = true
	s.turns[cmd.TurnID] = true
	s.deps.State.Unlock()
	// Epoch and generation 1 belong only to a newly recorded Task and Turn. They
	// are never derived from the Computer generation, a restored ProductTask or
	// startup metadata.
	binding := peer.IntentBinding{ProfileID: identity.ProfileID, BackendGeneration: identity.BackendGeneration, OwnerID: identity.OwnerID, SessionID: cmd.SessionID, TaskID: cmd.TaskID, TaskEpoch: 1, ParticipantID: participantID, TurnID: cmd.TurnID, OperationID: cmd.OperationID, TurnGeneration: 1}
	chat := s.chat
	if s.shared != nil {
		chat = s.shared
	}
	owner, err := chat.Admit(ctx, binding, cmd.Digest)
	if err != nil || owner == nil || !s.deps.Root.Inactive(fence) || ctx.Err() != nil {
		s.deps.Root.Poison()
		return nil, errChatAdmissionUnknown
	}
	// Retain the actual owner before further Computer IO. An uncertain later
	// boundary remains captured and poisoned; it cannot become a fresh admission.
	c := &preview{owner: owner, binding: binding, fence: fence}
	s.captured[cmd.OperationID] = c
	admitted, err := owner.Current()
	if err != nil {
		s.deps.Root.Poison()
		return nil, err
	}
	participant, err := s.deps.Store.Admit(ctx, revision, admission, authority.ParticipantAdmission{ParticipantID: binding.ParticipantID, Role: authority.Main, MutationOwnership: authority.NoOwnership})
	if err != nil || participant == nil || ctx.Err() != nil {
		s.deps.Root.Poison()
		return nil, errAdmissionUnknown
	}
	route, err := s.deps.Route(s.deps.Root.Admission(fence, admitted), *participant, approval)
	if err != nil {
		s.deps.Root.Poison()
		return nil, err
	}
	after, err := s.deps.Store.Status(ctx)
	if err != nil || revision == math.MaxUint64 || after.Revision != revision+1 || ctx.Err() != nil {
		s.deps.Root.Poison()
		return nil, errAdmissionUnknown
	}
	receipt := peer.IntentReceipt{OwnerID: binding.OwnerID, SessionID: binding.SessionID, TaskID: binding.TaskID, TaskEpoch: "1", ParticipantID: binding.ParticipantID, TurnID: binding.TurnID, Generation: "1", OperationID: cmd.OperationID, StoreRevision: strconv.FormatUint(after.Revision, 10)}
	// The route and the retained capture are installed with the fence held,
	// before it activates; a crossed fence installs nothing and is unknown.
	err = s.deps.Root.Commit(fence, true, func() {
		route.Install()
		retained := receipt
		c.admission = &retained
		c.issuer, c.clock = route.Issuer, route.Clock
		c.access, c.activation, c.issue = route.Access, s.deps.Root, s.deps.Issue
		c.seal = seal{participant: participant.Clone(), approval: approval.Clone()}
	})
	if err != nil {
		return nil, errAdmissionUnknown
	}
	return &AdmitResult{Receipt: receipt}, nil
}

// proposal is an admission that passed every check made before the claim.
type proposal struct {
	fence, revision uint64
	identity        repo.PublicationIdentity
	approval        authority.Approval
	admission       authority.Admission
	participantID   string
}

// propose makes every check that precedes the claim. None of them writes, so
// whatever it reports refused an admission that changed nothing. The caller
// holds Effects.
func (s *Service) propose(ctx context.Context, cmd AdmitCommand) (*proposal, error) {
	if s.chat == nil || s.deps.Root.Retiring() || ctx == nil || ctx.Err() != nil || cmd.Invalid {
		return nil, s.deps.Unavailable()
	}
	s.deps.State.Lock()
	publication, approval, known := s.deps.Root.Known()
	duplicate := s.tasks[cmd.TaskID] || s.turns[cmd.TurnID]
	s.deps.State.Unlock()
	if !known || publication != cmd.Publication || duplicate {
		return nil, s.deps.Unavailable()
	}
	fence, _ := strconv.ParseUint(cmd.Publication.Fence, 10, 64)
	revision, _ := strconv.ParseUint(cmd.Publication.StoreRevision, 10, 64)
	if !s.deps.Root.Inactive(fence) {
		return nil, s.deps.Unavailable()
	}
	policy, err := Policy(approval, cmd.WorkspaceIDs, s.deps.ValidID, s.deps.Unavailable)
	if err != nil {
		return nil, err
	}
	participantID, err := s.deps.NewID()
	if err != nil {
		return nil, err
	}
	authorityID, err := s.deps.NewID()
	if err != nil {
		return nil, err
	}
	// Validate the current native publication and the complete narrowed grant
	// before the first Chat journal effect. A stale/expired proposal must not
	// create a stranded live Chat membership. Store.Admit rechecks at commit.
	before, err := s.deps.Store.Status(ctx)
	if err != nil || !before.ApprovalPresent || before.Revision != revision || before.Generation != approval.Generation {
		return nil, s.deps.Unavailable()
	}
	identity := s.deps.Identity()
	admission := authority.Admission{Identity: authority.Identity{OwnerID: identity.OwnerID, SessionID: cmd.SessionID, TaskID: cmd.TaskID, TaskEpoch: 1}, AuthorityID: authorityID, ComputerID: identity.ComputerID, ComputerGeneration: approval.Generation, Policy: policy}
	if _, err := authority.Derive(approval, admission, s.deps.Clock.Now()); err != nil {
		return nil, err
	}
	return &proposal{fence: fence, revision: revision, identity: identity, approval: approval, admission: admission, participantID: participantID}, nil
}
