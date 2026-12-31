// Package handoff is the run of the handoff in one engine: the calls under way
// over every slot of it and from the owner, the one opening of the lifetime that
// serves them, its reader and its end.
package handoff

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/port/clock"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	// retireBudget is all that the end of the handoff takes. The release of the
	// scratch after it has two seconds of its own, and the desktop gives the
	// whole of a retirement 16 s.
	retireBudget = 9 * time.Second
	// changeBudget is how long of that a change under way is waited for.
	changeBudget = 5 * time.Second
)

// Dependencies are what one engine run composes the handoff from.
type Dependencies struct {
	Rights task.HandoffRights
	// Open opens the lifetime on the first call and answers its ports. launched is
	// what every launch over them is told to.
	Open  func(launched func()) (capability.HandoffParts, error)
	Clock clock.Clock
	// WithDeadline is context.WithDeadline, injected because this layer may not
	// reach it.
	WithDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)
	// Retire ends the lifetime that was opened, if one was, and then asks join
	// whether every call has returned.
	Retire func(ctx context.Context, join func(context.Context) bool) error
}

// Capability serves the handoff calls of one engine run. Settle, Retire and Wake
// of a nil one do nothing.
type Capability struct {
	rights task.HandoffRights
	parts  func() (*capability.HandoffParts, error)
	clock  clock.Clock
	within func(context.Context, time.Time) (context.Context, context.CancelFunc)
	retire func(context.Context, func(context.Context) bool) error

	total, patience time.Duration

	// mu guards the calls under way.
	mu     gate
	closed bool
	// used says that any call was taken.
	used bool
	// calls are all under way, changes those of them that may change something.
	calls, changes underWay
	wake           chan struct{}
	stopReading    context.CancelFunc

	settling once
	settled  bool          // every change ended within its wait
	left     time.Duration // what the wait left of total

	ending once
	told   error // what the one end of the handoff told
}

// New is nil without what opens and ends the lifetime.
func New(d Dependencies) *Capability {
	if d.Open == nil || d.Clock == nil || d.WithDeadline == nil || d.Retire == nil {
		return nil
	}
	c := &Capability{rights: d.Rights, clock: d.Clock, within: d.WithDeadline, retire: d.Retire,
		total: retireBudget, patience: changeBudget, mu: make(gate, 1), settling: once{gate: make(gate, 1)}, ending: once{gate: make(gate, 1)}}
	c.parts = opened(func() (*capability.HandoffParts, error) { return c.build(d.Open) })
	return c
}
