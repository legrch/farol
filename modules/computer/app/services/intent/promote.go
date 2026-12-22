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
	// Active waits for the fence, so the caller is checked after it.
	active := s.deps.Root.Active(c.fence)
	if ctx.Err() != nil || !active {
		s.deps.Root.Poison()
		return nil, errors.New("read_intent_promotion_unconfirmed")
	}
	return &PromoteResult{Handle: handle}, nil
}
