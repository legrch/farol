package intent

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
)

// WithdrawCommand discards a preview that was never promoted.
type WithdrawCommand struct {
	OperationID string
	Invalid     bool
	Receipt     peer.IntentReceipt
}

// WithdrawResult reports the known withdrawal.
type WithdrawResult struct{}

// Withdraw closes the preview's admission in Chat. A repeated withdrawal of a
// known one claims nothing.
func (s *Service) Withdraw(ctx context.Context, cmd WithdrawCommand) (*WithdrawResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if ctx == nil || ctx.Err() != nil || cmd.Invalid {
		return nil, errors.New("read_intent_invalid")
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	if c.promoted != nil {
		return nil, errors.New("read_intent_already_promoted")
	}
	if c.withdrawn {
		return &WithdrawResult{}, nil
	}
	if err = s.deps.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	if err = c.owner.Withdraw(ctx); err != nil || ctx.Err() != nil {
		s.deps.Root.Poison()
		return nil, errors.New("read_intent_withdrawal_unconfirmed")
	}
	c.withdrawn = true
	return &WithdrawResult{}, nil
}
