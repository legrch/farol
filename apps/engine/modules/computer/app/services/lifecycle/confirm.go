package lifecycle

import (
	"context"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type ConfirmCommand struct {
	Seen     Revision
	Patience time.Duration
}

type ConfirmResult struct{}

// Confirm is the final proof, after the tunnel parent has stopped: it revokes
// the launch and records that this Stop is over. One asked under an older
// revision, or a newer Stop or preparation during the proof, leaves it
// unconfirmed.
func (s *Service) Confirm(ctx context.Context, cmd ConfirmCommand) (*ConfirmResult, error) {
	var seen domain.Confirmed
	err := error(domain.ErrStop)
	if cmd.Seen.Lifetime == s.id {
		s.with(func(state *domain.State) { seen, err = state.Confirming(cmd.Seen.Stop) })
	}
	if err != nil {
		return nil, err
	}
	current := func() (changed error) {
		s.with(func(state *domain.State) {
			if state.Observed() != seen {
				changed = domain.ErrStop
			}
		})
		return changed
	}
	if err := s.proven(ctx, cmd.Patience, current); err != nil {
		return nil, err
	}
	s.with(func(state *domain.State) { err = state.Confirm(seen) })
	if err != nil {
		return nil, err
	}
	return &ConfirmResult{}, nil
}
