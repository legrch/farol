package intent

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// PromoteIntentCommand is the explicit Send of a preview.
type PromoteIntentCommand struct {
	OperationID string
	Receipt     intent.Receipt
	Promotion   intent.Promotion
}

// PromoteIntentResult names the retained turn.
type PromoteIntentResult struct {
	Handle intent.Handle
}

// PromoteIntent turns the preview into its turn, once, with the resolved selection of
// the approved account. An exact replay returns the retained turn.
//
// Chat stages the turn and queues it only on Confirm, after the checks here, so
// no preparation reserves a turn whose promotion is left unconfirmed. These
// checks wait on the root's locks, which come before Chat's gate, so Chat is
// never asked to run them.
func (s *Service) PromoteIntent(ctx context.Context, cmd PromoteIntentCommand) (*PromoteIntentResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if ctx == nil || ctx.Err() != nil {
		return nil, errInvalid
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	in := cmd.Promotion
	if c.promoted != nil {
		if c.promoteInput == nil || *c.promoteInput != in {
			return nil, errConflict
		}
		return &PromoteIntentResult{Handle: *c.promoted}, nil
	}
	if c.withdrawn {
		return nil, domain.IntentRefusal("read_intent_withdrawn")
	}
	if c.account == nil {
		return nil, domain.IntentRefusal("read_intent_account_not_approved")
	}
	if c.modelCapture == nil || c.modelCapture.Selection != in.Selection || c.modelCapture.Resolution != in.Resolution || c.modelCapture.Required != in.Required {
		return nil, domain.IntentRefusal("read_intent_selection_not_owned")
	}
	if err = s.deps.Claim.Consume(cmd.OperationID); err != nil {
		return nil, err
	}
	if !s.deps.Root.Active(c.fence) {
		return nil, errAuthorityWithdrawn
	}
	id, err := s.deps.IDs.NewID()
	if err != nil {
		return nil, err
	}
	turn, err := c.owner.Promote(ctx, peerport.PromoteParams{
		Promotion: in,
		Authorize: c.authorize,
	})
	// A refusal captured nothing: the preview may still be promoted.
	var refused domain.IntentRefusal
	if errors.As(err, &refused) {
		return nil, refused
	}
	if err != nil || turn == nil || ctx.Err() != nil {
		// An uncertain promotion is never repaired by a second admission, a
		// different host route or a fresh prompt. The owning service retains it.
		s.deps.Root.Poison()
		return nil, errPromotionUnconfirmed
	}
	handle, err := turn.Retain(ctx, peerport.RetainParams{
		ID:         id,
		BeforeSend: c.checkDisclosure,
	})
	if err != nil || handle.ID != id || !identity.OperationID(handle.ID) || handle.Binding != c.binding {
		// Chat has staged the admission. Never confirm or replace it.
		s.deps.Root.Poison()
		return nil, errPromotionUnconfirmed
	}
	// Registering may have waited past the caller or past the authority. The
	// exact promotion is kept first, so that nothing is admitted in its place,
	// and its handle is shown only while both still hold.
	c.promoteInput, c.promoted = &in, &handle
	// Nothing is queued or sent yet. Chat calls check after its queueing write,
	// with the writer still held, so a turn whose caller or authority is lost is
	// cancelled before any preparation can reserve it. An unknown queueing is
	// never repeated.
	held := false
	check := func() bool {
		if held = s.live(ctx, c); !held {
			// Poisoned first: from here the turn's own check refuses any Send.
			s.deps.Root.Poison()
		}
		return held
	}
	if !s.live(ctx, c) || turn.Confirm(ctx, check) != nil || !held {
		s.deps.Root.Poison()
		return nil, errPromotionUnconfirmed
	}
	return &PromoteIntentResult{Handle: handle}, nil
}

var (
	errConflict             = errors.New("read_intent_conflict")
	errAuthorityWithdrawn   = errors.New("read_intent_authority_withdrawn")
	errPromotionUnconfirmed = errors.New("read_intent_promotion_unconfirmed")
)

// live reports that the caller still waits and the preview's authority holds.
// Active waits for the fence, so the caller is checked after it.
func (s *Service) live(ctx context.Context, c *preview) bool {
	active := s.deps.Root.Active(c.fence)
	return ctx.Err() == nil && active
}

var (
	errAuthorityUnavailable = errors.New("read_intent_authority_unavailable")
	errAuthorityCrossed     = errors.New("read_intent_authority_crossed")
)

// checkDisclosure is the early refusal ahead of a Send through the registered
// handle: it avoids dispatch IO when the captured route is already revoked.
// authorize below independently checks the final physical disclosure boundary.
func (c *preview) checkDisclosure(ctx context.Context) error {
	if c == nil || c.issuer == nil {
		return errAuthorityUnavailable
	}
	lease, err := c.issuer.Admit(ctx, authority.Read)
	if err != nil {
		return err
	}
	if lease.Binding() != c.binding.Computer(c.binding.TurnID) {
		return errAuthorityCrossed
	}
	return lease.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: c.binding.ParticipantID,
		Inspect:       disclosable,
	})
}

// authorize is required by the promoted Chat turn, including callers that
// bypass the registered handle. The specialized current belongs to its exact
// known dispatch, not a positive ordinary admission reconstructed from IDs. The
// order is Access snapshot, activation fence, account grant, exact Send; the
// account facts are read before all of them. It takes no root gate.
func (c *preview) authorize(ctx context.Context, send peerport.IntentSend) error {
	if c == nil || c.access == nil || c.activation == nil || c.issuer == nil || send == nil {
		return errAuthorityUnavailable
	}
	var admitted peerport.CurrentTaskAdmission = send
	if c.account != nil {
		var err error
		admitted, err = c.account.Guard(ctx, send)
		if err != nil {
			return err
		}
	}
	issuer, err := c.execution.Issue(capabilityport.IssueParams{
		Access: c.access,
		Clock:  c.clock,
		ComposeParams: capabilityport.ComposeParams{
			Current: c.activation.Admission(capabilityport.AdmissionParams{
				Fence:   c.fence,
				Current: admitted,
			}),
			Participant: c.seal.participant,
			Approval:    c.seal.approval,
		},
	})
	if err != nil {
		return err
	}
	lease, err := issuer.Admit(ctx, authority.Read)
	if err != nil {
		return err
	}
	// The exact Chat capability supplies the current turn. Follow keeps the same
	// admitted task/participant ceiling but has a new turn and operation identity.
	// Never reconstruct a current turn from the original preview receipt.
	live := lease.Binding()
	if live.TurnID == "" || live != c.binding.Computer(live.TurnID) {
		return errAuthorityCrossed
	}
	return lease.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: c.binding.ParticipantID,
		Inspect:       disclosable,
	})
}

// disclosable requires a present participant and approval.
func disclosable(snapshot authority.Snapshot) error {
	if snapshot.Participant == nil || snapshot.Approval == nil {
		return errAuthorityUnavailable
	}
	return nil
}
