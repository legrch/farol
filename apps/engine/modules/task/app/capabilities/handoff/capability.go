// Package handoff is the run of the handoff in one engine: the calls under way
// over every slot of it and from the owner, the one opening of the lifetime that
// serves them, its reader and its end.
package handoff

import (
	"context"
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

// Deps are what one engine run composes the handoff from.
type Deps struct {
	Rights task.HandoffRights
	// Open opens the lifetime on the first call and answers its ports. launched is
	// what every launch over them is told to.
	Open      capabilityport.HandoffOpener
	Clock     clock.Clock
	Deadlines clock.Deadlines
	// Agents ends the preparation and the reach under way, Daemon the commands
	// of the daemon and Discovery the reads of the search for Codex.
	Agents    capabilityport.HandoffOwner
	Daemon    capabilityport.HandoffOwner
	Discovery capabilityport.HandoffOwner
	// Lifetime ends the lifetime that was opened, if one was, and then asks join
	// whether every call has returned.
	Lifetime capabilityport.HandoffLifetime
}

// Capability serves the handoff calls of one engine run. Settle, Retire and Wake
// of a nil one do nothing.
type Capability struct {
	rights    task.HandoffRights
	parts     func() (*capabilityport.HandoffParts, error)
	clock     clock.Clock
	deadlines clock.Deadlines

	agents    capabilityport.HandoffOwner
	daemon    capabilityport.HandoffOwner
	discovery capabilityport.HandoffOwner
	lifetime  capabilityport.HandoffLifetime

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

// New is nil without what opens the lifetime and what bounds its end. The owners
// are asked for their end when it comes.
func New(d Deps) *Capability {
	if d.Open == nil || d.Clock == nil || d.Deadlines == nil {
		return nil
	}
	c := &Capability{
		rights:    d.Rights,
		clock:     d.Clock,
		deadlines: d.Deadlines,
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
