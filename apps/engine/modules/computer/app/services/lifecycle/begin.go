package lifecycle

import (
	"context"
	"time"
)

// BeginCommand is the core's own start and what it knows of the run before it.
// Drained: the host saw it end, and Start refuses where no recorded retirement
// proves that.
type BeginCommand struct {
	Fresh, Drained bool
	// Stop releases the original Stop an earlier run left unfinished, once a
	// fresh start has proven it over. Nil where the core holds none.
	Stop func(context.Context, bool) (bool, error)
	// Start is the core's own start.
	Start func(context.Context) error
}

type BeginResult struct{}

// Begin runs the core's own start over the launch root. A fresh one first goes
// past an inherited Stop, and keeps every member out from before Start creates
// anything until it has returned. The successor of a drained run goes past its
// Stop once Start has proven the drain; where the root says otherwise the Stop
// stays unconfirmed, which holds back no start of a core. Any other one just
// runs. A nil Service is a launch without a state directory, which has no root
// to pass anything in: the start just runs.
func (s *Service) Begin(ctx context.Context, cmd BeginCommand) (*BeginResult, error) {
	if s == nil || !cmd.Fresh {
		if err := cmd.Start(ctx); err != nil {
			return nil, err
		}
		if s != nil && cmd.Drained {
			_, _ = s.Inherit(ctx, InheritCommand{Patience: leaving})
		}
		return &BeginResult{}, nil
	}
	if _, err := s.Fresh(ctx, FreshCommand{Admit: cmd.Start, Inherited: cmd.Stop}); err != nil {
		return nil, err
	}
	return &BeginResult{}, nil
}

// leaving is how long the start of a core waits for a member of a run that
// ended.
const leaving = time.Second
