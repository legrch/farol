package intent

import (
	"context"
	"errors"

	intentdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// PromoteCommand is the explicit Send of a preview.
type PromoteCommand struct {
	OperationID string
	Receipt     intentdomain.Receipt
	Promotion   intentdomain.Promotion
}

// PromoteResult names the retained turn.
type PromoteResult struct{ Handle intentdomain.Handle }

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
		return &PromoteResult{Handle: *c.promoted}, nil
	}
	if c.withdrawn {
		return nil, intentdomain.Refusal("read_intent_withdrawn")
	}
	if c.account == nil {
		return nil, intentdomain.Refusal("read_intent_account_not_approved")
	}
	if c.modelCapture == nil || c.modelCapture.Selection != in.Selection || c.modelCapture.Resolution != in.Resolution || c.modelCapture.Required != in.Required {
		return nil, intentdomain.Refusal("read_intent_selection_not_owned")
	}
	if err = s.deps.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	if !s.deps.Root.Active(c.fence) {
		return nil, errAuthorityWithdrawn
	}
	id, err := s.deps.NewID()
	if err != nil {
		return nil, err
	}
	turn, err := c.owner.Promote(ctx, in, c.authorize)
	// A refusal captured nothing: the preview may still be promoted.
	var refused intentdomain.Refusal
	if errors.As(err, &refused) {
		return nil, refused
	}
	if err != nil || turn == nil || ctx.Err() != nil {
		// An uncertain promotion is never repaired by a second admission, a
		// different host route or a fresh prompt. The owning service retains it.
		s.deps.Root.Poison()
		return nil, errPromotionUnconfirmed
	}
	handle, err := turn.Retain(id, c.checkDisclosure)
	if err != nil || handle.ID != id || !s.deps.ValidID(handle.ID) || handle.Binding != c.binding {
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
	return &PromoteResult{Handle: handle}, nil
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
