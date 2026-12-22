package intent

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/port"
)

// PromoteCommand is the explicit Send of a preview.
type PromoteCommand struct {
	OperationID string
	Invalid     bool
	Receipt     port.IntentReceipt
	Promotion   port.IntentPromotion
}

// PromoteResult names the retained turn.
type PromoteResult struct{ Handle port.IntentHandle }

// Promote turns the preview into its turn, once, with the resolved selection of
// the approved account. An exact replay returns the retained turn.
//
// Chat stages the turn and queues it only on Confirm, after the checks here, so
// no preparation reserves a turn whose promotion is left unconfirmed. These
// checks wait on the root's locks, which come before Chat's gate, so Chat is
// never asked to run them.
func (s *Service) Promote(ctx context.Context, cmd PromoteCommand) (*PromoteResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if ctx == nil || ctx.Err() != nil || cmd.Invalid {
		return nil, errors.New("read_intent_invalid")
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	in := cmd.Promotion
	if c.promoted != nil {
		if c.promoteInput == nil || *c.promoteInput != in {
			return nil, errors.New("read_intent_conflict")
		}
		return &PromoteResult{Handle: *c.promoted}, nil
	}
	if c.withdrawn {
		return nil, port.IntentRefusal("read_intent_withdrawn")
	}
	if c.account == nil || c.accountRevoked {
		return nil, port.IntentRefusal("read_intent_account_not_approved")
	}
	if c.modelCapture == nil || c.modelCapture.Selection != in.Selection || c.modelCapture.Resolution != in.Resolution || c.modelCapture.Required != in.Required {
		return nil, port.IntentRefusal("read_intent_selection_not_owned")
	}
	if err = s.deps.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	if !s.deps.Root.Active(c.fence) {
		return nil, errors.New("read_intent_authority_withdrawn")
	}
	id, err := s.deps.NewID()
	if err != nil {
		return nil, err
	}
	turn, err := c.owner.Promote(ctx, in, c.authorize)
	if err != nil || turn == nil || ctx.Err() != nil {
		// An uncertain promotion is never repaired by a second admission, a
		// different host route or a fresh prompt. The owning service retains it.
		s.deps.Root.Poison()
		return nil, errors.New("read_intent_promotion_unconfirmed")
	}
	handle := turn.Retain(id, c.checkDisclosure)
	// Registering may have waited past the caller or past the authority. The
	// exact promotion is kept first, so that nothing is admitted in its place,
	// and its handle is shown only while both still hold.
	c.promoteInput, c.promoted = &in, &handle
	// Nothing is queued or sent yet. An unknown queueing is never repeated.
	if !s.live(ctx, c) || turn.Confirm(ctx) != nil {
		s.deps.Root.Poison()
		return nil, errors.New("read_intent_promotion_unconfirmed")
	}
	// Queueing may have waited too. The turn is queued and its handle unshown,
	// so it leaves the queue again. A Cancel that fails changes nothing more.
	if !s.live(ctx, c) {
		// Poisoned first: from here the turn's own check refuses any Send.
		s.deps.Root.Poison()
		_ = turn.Cancel(context.WithoutCancel(ctx))
		return nil, errors.New("read_intent_promotion_unconfirmed")
	}
	return &PromoteResult{Handle: handle}, nil
}

// live reports that the caller still waits and the preview's authority holds.
// Active waits for the fence, so the caller is checked after it.
func (s *Service) live(ctx context.Context, c *preview) bool {
	active := s.deps.Root.Active(c.fence)
	return ctx.Err() == nil && active
}
