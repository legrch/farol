package lifecycle

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// ServeCallCommand says what a call is to the membership.
type ServeCallCommand struct {
	Class Class
	// SaysOutcome is set for a settling change that reports its own outcome.
	SaysOutcome bool
}

// ServeCall runs the call of the member by the rules of its class, or refuses it
// without running it. An error of a call that ran takes the place of what the
// call answered.
func (on Serving) ServeCall(ctx context.Context, cmd ServeCallCommand) error {
	c := on.service
	if !c.enter(1) {
		return domain.ErrLifecycleUnjoined
	}
	defer c.enter(-1)
	var err error
	switch cmd.Class {
	case Recording:
		on.run(ctx, Under{})
	case Searching:
		err = c.search(ctx, on.run)
	case Settling:
		err = c.settle(ctx, cmd.SaysOutcome, on.run)
	default:
		err = c.fenced(ctx, on.run, false, nil, nil)
	}
	return err
}

// Serving binds what one call of the member runs to its membership.
type Serving struct {
	service *Service
	run     func(context.Context, Under)
}

// For is the serving of one call, which run dispatches.
func For(s *Service, run func(context.Context, Under)) Serving {
	return Serving{
		service: s,
		run:     run,
	}
}

// Class is what a call of a member is to the fence, and to a Stop.
type Class uint8

const (
	// working runs inside the fence. Every call that is not known as another
	// class is one.
	working Class = iota
	// Recording records or flushes what a member did. It starts no effect and
	// finds nothing out, so neither a summary nor a Stop refuses it.
	Recording
	// Searching reads only and may take seconds, so it gives way to a Stop and to
	// whoever takes the fence alone.
	Searching
	// Settling ends its own wait at a Stop, of which it is told.
	Settling
)

// Under is what a call can learn of a Stop while it runs.
type Under struct {
	// stands says whether a Stop stands now. A Recording call has none.
	stands func(context.Context) bool
	// Ending is closed at a Stop. Only a Settling call has one.
	Ending <-chan struct{}
}

// fenced runs one call inside the execution fence. A Stop that stands before
// it is dispatched refuses it; one that arrives while it runs leaves its
// outcome unknown, unless it is a change that was told of the Stop and says that
// itself. giveWay is set for a call that only reads.
func (c *Service) fenced(ctx context.Context, run func(context.Context, Under), saysOutcome bool, ending <-chan struct{}, giveWay func(error)) error {
	if c.stopping(ctx) {
		return domain.ErrLifecycleStopping
	}
	held, err := c.deps.Fence.Admit(ctx, giveWay)
	if err != nil {
		return err
	}
	// Given up once, also when the call panics.
	defer func() { _ = held.Release() }()
	// A Stop may have arrived while the fence was awaited.
	if c.stopping(ctx) {
		if held.Release() != nil {
			return domain.ErrFenceRelease
		}
		return domain.ErrLifecycleStopping
	}
	run(ctx, Under{
		stands: c.stopping,
		Ending: ending,
	})
	if held.Release() != nil {
		return domain.ErrFenceRelease
	}
	if !(ending != nil && saysOutcome) && c.stopping(ctx) {
		return domain.ErrLifecycleOvertaken
	}
	return nil
}

// settle runs a call that ends its own wait at a Stop, and tells it of one.
// Its context stays: a change still has to store and to answer what it knows.
func (c *Service) settle(ctx context.Context, saysOutcome bool, run func(context.Context, Under)) error {
	now, err := c.deps.Root.Observe(ctx)
	if err != nil {
		return domain.ErrLifecycleStopping
	}
	waiting, over := context.WithCancel(ctx)
	defer over()
	ending := make(chan struct{})
	go c.endAtStop(waiting, now.Raised, func() { close(ending) })
	return c.fenced(ctx, run, saysOutcome, ending, nil)
}

// search runs a search inside the fence and ends it at a Stop, or for
// whoever takes the fence alone. A search may wait for its place and scans for
// seconds, holding the fence and the membership they wait for. It reads only, so
// they come first: the search is refused with the reason and nothing it found
// is disclosed.
func (c *Service) search(ctx context.Context, run func(context.Context, Under)) error {
	now, err := c.deps.Root.Observe(ctx)
	if err != nil {
		return domain.ErrLifecycleStopping
	}
	searching, end := context.WithCancelCause(ctx)
	defer end(nil)
	go c.endAtStop(searching, now.Raised, func() { end(domain.ErrLifecycleStopping) })
	err = c.fenced(searching, run, false, nil, end)
	// An admission that was not given up is said whatever else happened; it
	// carries nothing of the search.
	if errors.Is(err, domain.ErrFenceRelease) {
		return err
	}
	if c.stopping(ctx) {
		return domain.ErrLifecycleStopping
	}
	var why *failure.Error
	if errors.As(context.Cause(searching), &why) {
		return why
	}
	return err
}

// enter counts calls under way, and refuses a new one outside a membership.
func (c *Service) enter(calls int) bool {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	if calls > 0 && (c.member == nil || c.left) {
		return false
	}
	c.calls += calls
	return true
}

// endAtStop calls end once a Stop stands, and returns with ctx. Another owner's
// Stop is only its marker, so that is looked at as well.
func (c *Service) endAtStop(ctx context.Context, raised <-chan struct{}, end func()) {
	look, stop := c.deps.Timers.Ticker(watch)
	defer stop()
	for {
		select {
		case <-raised:
		case <-look:
			if !c.stopping(ctx) {
				continue
			}
		case <-ctx.Done():
			return
		}
		end()
		return
	}
}

// stopping reports a standing Stop. A marker that cannot be read counts as one.
func (c *Service) stopping(ctx context.Context) bool {
	now, err := c.deps.Root.Observe(ctx)
	return err != nil || now.Stopping
}

// Stoppable reports whether the call observes a Stop.
func (u Under) Stoppable() bool {
	return u.stands != nil
}

// Stands asks about a Stop at this point in a stoppable call.
func (u Under) Stands(ctx context.Context) bool {
	return u.stands(ctx)
}
