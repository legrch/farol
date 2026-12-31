package lifecycle

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Inherit passes the Stop which that run left. It is asked by the successor of
// a run whose drain was proven, and before anybody can stop anything here;
// patience is how long a member that is just leaving is waited for. Its end is known once every
// member is excluded and no shell command is unproven, as for a Stop of this
// owner's own. It writes nothing and acknowledges nothing. Where it is refused
// the Stop stays unconfirmed.
func (s *Capability) Inherit(ctx context.Context, patience time.Duration) error {
	if err := s.proven(ctx, patience, nil); err != nil {
		return err
	}
	err := error(domain.ErrLifecycleStop)
	s.with(func(state *lifecycle.State) {
		if state.Stops() == 0 {
			state.Fresh()
			err = nil
		}
	})
	if err != nil {
		return err
	}
	return nil
}
