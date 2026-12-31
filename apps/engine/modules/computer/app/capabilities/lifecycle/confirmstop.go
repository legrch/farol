package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// ConfirmStop is the final proof, after the tunnel parent has stopped: it revokes
// the launch and records that this Stop is over. One asked under an older
// revision, or a newer Stop or preparation during the proof, leaves it
// unconfirmed.
func (s *Capability) ConfirmStop(ctx context.Context, seen connector.StartRevision) error {
	var confirming lifecycle.Confirmed
	err := error(domain.ErrLifecycleStop)
	if seen.Lifetime == s.id {
		s.with(func(state *lifecycle.State) { confirming, err = state.Confirming(seen.Stop) })
	}
	if err != nil {
		return err
	}
	current := func() (changed error) {
		s.with(func(state *lifecycle.State) {
			if state.Observed() != confirming {
				changed = domain.ErrLifecycleStop
			}
		})
		return changed
	}
	if err := s.proven(ctx, 0, current); err != nil {
		return err
	}
	s.with(func(state *lifecycle.State) { err = state.Confirm(confirming) })
	if err != nil {
		return err
	}
	return nil
}
