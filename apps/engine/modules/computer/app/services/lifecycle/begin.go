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
}

type BeginResult struct{}

// Begin runs the core's own start over the launch root. A fresh one first goes
// past an inherited Stop, and keeps every member out from before Start creates
// anything until it has returned. The successor of a drained run goes past its
// Stop once Start has proven the drain; where the root says otherwise the Stop
// stays unconfirmed, which holds back no start of a core. Any other one just
// runs. A nil Service is a launch without a state directory, which has no root
// to pass anything in: the start just runs.
func (launch Startup) Begin(ctx context.Context, cmd BeginCommand) (*BeginResult, error) {
	s := launch.lifetime
	if s == nil || !cmd.Fresh {
		if err := launch.start(ctx); err != nil {
			return nil, err
		}
		if s != nil && cmd.Drained {
			_, _ = s.Inherit(ctx, InheritCommand{Patience: leaving})
		}
		return &BeginResult{}, nil
	}
	if _, err := launch.Fresh(ctx, FreshCommand{}); err != nil {
		return nil, err
	}
	return &BeginResult{}, nil
}

// Startup keeps admission and the previous stop together for one launch.
type Startup struct {
	lifetime *Service
	start    func(context.Context) error
	stop     func(context.Context, bool) (bool, error)
}

// Starting binds the native start and optional inherited stop to this launch.
func Starting(s *Service, start func(context.Context) error, stop func(context.Context, bool) (bool, error)) Startup {
	return Startup{s, start, stop}
}

// leaving is how long the start of a core waits for a member of a run that
// ended.
const leaving = time.Second
