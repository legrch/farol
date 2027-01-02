// Package handoff is the run of the handoff in one engine: the calls under way
// over every slot of it and from the owner, the one opening of the lifetime that
// serves them, its reader and its end.
package handoff

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	// retireBudget is all that the end of the handoff takes. The release of the
	// scratch after it has two seconds of its own, and the desktop gives the
	// whole of a retirement 16 s.
	retireBudget = 9 * time.Second
	// changeBudget is how long of that a change under way is waited for.
	changeBudget = 5 * time.Second
	// agentDrain bounds the wait for the end of the agents' side within the
	// retirement.
	agentDrain = 2 * time.Second
)

// errUnnamed is a step that was not given. Whether an owner exists is decided
// inside its step, so a missing one is a mistake of composition, and passing over
// it would report an owner ended that was not.
var errUnnamed = errors.New("handoff: an owner has no step")

// Step ends something of one owner within ctx. Every step is given, also for an
// owner that this run never made: a nil step fails.
type Step func(context.Context) error

func (s Step) run(ctx context.Context) error {
	if s == nil {
		return errUnnamed
	}
	return s(ctx)
}

// Deps are what one engine run composes the handoff from.
type Deps struct {
	Rights task.HandoffRights
	// Open opens the lifetime on the first call and answers its ports. launched is
	// what every launch over them is told to.
	Open  func(launched func()) (capabilityport.HandoffParts, error)
	Clock clock.Clock
	// WithDeadline is context.WithDeadline, injected because this layer may not
	// reach it.
	WithDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)
	// WithTimeout is context.WithTimeout, injected for the same reason.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	// Agents ends the preparation and the reach under way, Daemon the commands
	// of the daemon and Discovery the reads of the search for Codex.
	Agents    Step
	Daemon    Step
	Discovery Step
	// Lifetime ends the lifetime that was opened, if one was, and then asks join
	// whether every call has returned.
	Lifetime func(ctx context.Context, join func(context.Context) bool) error
}

// Capability serves the handoff calls of one engine run. Settle, Retire and Wake
// of a nil one do nothing.
type Capability struct {
	rights  task.HandoffRights
	parts   func() (*capabilityport.HandoffParts, error)
	clock   clock.Clock
	within  func(context.Context, time.Time) (context.Context, context.CancelFunc)
	bounded func(context.Context, time.Duration) (context.Context, context.CancelFunc)

	agents    Step
	daemon    Step
	discovery Step
	lifetime  func(context.Context, func(context.Context) bool) error

	total    time.Duration
	patience time.Duration

	// mu guards the calls under way.
	mu     gate.Lock
	closed bool
	// used says that any call was taken.
	used bool
	// calls are all under way, changes those of them that may change something.
	calls       underWay
	changes     underWay
	wake        chan struct{}
	stopReading context.CancelFunc

	settling once
	settled  bool          // every change ended within its wait
	left     time.Duration // what the wait left of total

	ending once
	told   error // what the one end of the handoff told
}

// New is nil without what opens the lifetime and what bounds its end. The steps
// of the end are asked for when it comes.
func New(d Deps) *Capability {
	if d.Open == nil || d.Clock == nil || d.WithDeadline == nil || d.WithTimeout == nil {
		return nil
	}
	c := &Capability{
		rights:    d.Rights,
		clock:     d.Clock,
		within:    d.WithDeadline,
		bounded:   d.WithTimeout,
		agents:    d.Agents,
		daemon:    d.Daemon,
		discovery: d.Discovery,
		lifetime:  d.Lifetime,
		total:     retireBudget,
		patience:  changeBudget,
		mu:        gate.New(),
		settling:  once{gate: gate.New()},
		ending:    once{gate: gate.New()},
	}
	c.parts = opened(func() (*capabilityport.HandoffParts, error) { return c.build(d.Open) })
	return c
}
