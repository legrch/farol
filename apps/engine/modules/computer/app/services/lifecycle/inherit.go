package lifecycle

import (
	"context"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// InheritCommand is asked by the successor of a run whose drain was proven, and
// before anybody can stop anything here.
type InheritCommand struct {
	// Patience is how long a member that is just leaving is waited for.
	Patience time.Duration
}

type InheritResult struct{}

// Inherit passes the Stop which that run left. Its end is known once every
// member is excluded and no shell command is unproven, as for a Stop of this
// owner's own. It writes nothing and acknowledges nothing. Where it is refused
// the Stop stays unconfirmed.
func (s *Service) Inherit(ctx context.Context, cmd InheritCommand) (*InheritResult, error) {
	if err := s.proven(ctx, cmd.Patience, nil); err != nil {
		return nil, err
	}
	err := error(domain.ErrStop)
	s.with(func(state *domain.State) {
		if state.Stops() == 0 {
			state.Fresh()
			err = nil
		}
	})
	if err != nil {
		return nil, err
	}
	return &InheritResult{}, nil
}
