package lifecycle

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	execution "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type ServeCommand struct {
	Class Class
	// Says is a Settling change: told of the Stop, it says its outcome itself.
	Says bool
	// Run is the call. What it answers stands only where Serve gives no error.
	Run func(context.Context, Under)
}

type ServeResult struct{}

// Serve runs one call of the member by the rules of its class, or refuses it
// without running it. An error of a call that ran takes the place of what the
// call answered.
func (c *Connection) Serve(ctx context.Context, cmd ServeCommand) (*ServeResult, error) {
	if !c.enter(1) {
		return nil, domain.ErrUnjoined
	}
	defer c.enter(-1)
	if err := c.serve(ctx, cmd); err != nil {
		return nil, err
	}
	return &ServeResult{}, nil
}

// Class is what a call of a member is to the fence, and to a Stop.
type Class uint8

const (
	// Working runs inside the fence. Every call that is not known as another
	// class is one.
	Working Class = iota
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
	// Stands says whether a Stop stands now. A Recording call has none.
	Stands func(context.Context) bool
	// Ending is closed at a Stop. Only a Settling call has one.
	Ending <-chan struct{}
}

func (c *Connection) serve(ctx context.Context, cmd ServeCommand) error {
	switch cmd.Class {
	case Recording:
		cmd.Run(ctx, Under{})
		return nil
	case Searching:
		return c.search(ctx, cmd)
	case Settling:
		return c.settle(ctx, cmd)
	}
	return c.fenced(ctx, cmd, nil, nil)
}

// fenced runs one call inside the execution fence. A Stop that stands before
// it is dispatched refuses it; one that arrives while it runs leaves its
// outcome unknown, unless it is a change that was told of the Stop and says that
// itself. giveWay is set for a call that only reads.
func (c *Connection) fenced(ctx context.Context, cmd ServeCommand, ending <-chan struct{}, giveWay func(error)) error {
	if c.stopping(ctx) {
		return domain.ErrStopping
	}
	held, err := c.Fence.Admit(ctx, giveWay)
	if err != nil {
		return err
	}
	// Given up once, also when the call panics.
	defer func() { _ = held.Release() }()
	// A Stop may have arrived while the fence was awaited.
	if c.stopping(ctx) {
		if held.Release() != nil {
			return execution.ErrRelease
		}
		return domain.ErrStopping
	}
	cmd.Run(ctx, Under{Stands: c.stopping, Ending: ending})
	if held.Release() != nil {
		return execution.ErrRelease
	}
	if says := ending != nil && cmd.Says; !says && c.stopping(ctx) {
		return domain.ErrOvertaken
	}
	return nil
}

// settle runs a call that ends its own wait at a Stop, and tells it of one.
// Its context stays: a change still has to store and to answer what it knows.
func (c *Connection) settle(ctx context.Context, cmd ServeCommand) error {
	now, err := c.lifetime.Observe(ctx, ObserveQuery{})
	if err != nil {
		return domain.ErrStopping
	}
	waiting, over := context.WithCancel(ctx)
	defer over()
	ending := make(chan struct{})
	go c.endAtStop(waiting, now.Raised, func() { close(ending) })
	return c.fenced(ctx, cmd, ending, nil)
}

// search runs a search inside the fence and ends it at a Stop, or for
// whoever takes the fence alone. A search may wait for its place and scans for
// seconds, holding the fence and the membership they wait for. It reads only, so
// they come first: the search is refused with the reason and nothing it found
// is disclosed.
func (c *Connection) search(ctx context.Context, cmd ServeCommand) error {
	now, err := c.lifetime.Observe(ctx, ObserveQuery{})
	if err != nil {
		return domain.ErrStopping
	}
	searching, end := context.WithCancelCause(ctx)
	defer end(nil)
	go c.endAtStop(searching, now.Raised, func() { end(domain.ErrStopping) })
	err = c.fenced(searching, cmd, nil, end)
	// An admission that was not given up is said whatever else happened; it
	// carries nothing of the search.
	if errors.Is(err, execution.ErrRelease) {
		return err
	}
	if c.stopping(ctx) {
		return domain.ErrStopping
	}
	var why *failure.Error
	if errors.As(context.Cause(searching), &why) {
		return why
	}
	return err
}

// enter counts calls under way, and refuses a new one outside a membership.
func (c *Connection) enter(calls int) bool {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	if calls > 0 && (c.member == nil || c.left) {
		return false
	}
	c.calls += calls
	return true
}

// endAtStop calls end once a Stop stands, and returns with ctx. Another owner's
// Stop is only its marker, so that is looked at as well.
func (c *Connection) endAtStop(ctx context.Context, raised <-chan struct{}, end func()) {
	look, stop := c.Timers.Ticker(watch)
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
