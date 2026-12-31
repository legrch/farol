package intent

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// WithdrawCommand discards a preview that was never promoted.
type WithdrawCommand struct {
	OperationID string
	Receipt     intent.Receipt
}

// WithdrawResult reports the known withdrawal.
type WithdrawResult struct{}

// Withdraw closes the preview's admission in Chat. A repeated withdrawal of a
// known one claims nothing, and one that Chat began and did not confirm is not
// begun again: Chat answers the repeat from its record.
//
// The caller's context bounds only the wait before the claim. Chat's two writes
// then end without it, because a caller that left would make a withdrawal that
// was written unknown.
func (s *Service) Withdraw(ctx context.Context, cmd WithdrawCommand) (*WithdrawResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if ctx == nil || ctx.Err() != nil {
		return nil, errInvalid
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	if c.promoted != nil {
		return nil, errAlreadyPromoted
	}
	if c.withdrawn {
		return &WithdrawResult{}, nil
	}
	if err = s.deps.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	err = c.owner.Withdraw(context.WithoutCancel(ctx))
	// A refusal began nothing: the preview may still be withdrawn.
	var refused domain.IntentRefusal
	if errors.As(err, &refused) {
		return nil, refused
	}
	if err != nil {
		s.deps.Root.Poison()
		return nil, errWithdrawalUnconfirmed
	}
	c.withdrawn = true
	return &WithdrawResult{}, nil
}

var (
	errAlreadyPromoted       = errors.New("read_intent_already_promoted")
	errWithdrawalUnconfirmed = errors.New("read_intent_withdrawal_unconfirmed")
)
