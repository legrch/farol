package intent

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// WithdrawIntentCommand discards a preview that was never promoted.
type WithdrawIntentCommand struct {
	OperationID string
	Receipt     intent.Receipt
}

// WithdrawIntent closes the preview's admission in Chat. A repeated withdrawal of a
// known one claims nothing, and one that Chat began and did not confirm is not
// begun again: Chat answers the repeat from its record.
//
// The caller's context bounds only the wait before the claim. Chat's two writes
// then end without it, because a caller that left would make a withdrawal that
// was written unknown.
func (s *Service) WithdrawIntent(ctx context.Context, cmd WithdrawIntentCommand) error {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if ctx == nil || ctx.Err() != nil {
		return errInvalid
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return err
	}
	if c.promoted != nil {
		return errAlreadyPromoted
	}
	if c.withdrawn {
		return nil
	}
	if err = s.deps.Claim.Consume(cmd.OperationID); err != nil {
		return err
	}
	err = c.owner.Withdraw(context.WithoutCancel(ctx))
	// A refusal began nothing: the preview may still be withdrawn.
	var refused domain.IntentRefusal
	if errors.As(err, &refused) {
		return refused
	}
	if err != nil {
		s.deps.Root.Poison()
		return errWithdrawalUnconfirmed
	}
	c.withdrawn = true
	return nil
}

var (
	errAlreadyPromoted       = errors.New("read_intent_already_promoted")
	errWithdrawalUnconfirmed = errors.New("read_intent_withdrawal_unconfirmed")
)
