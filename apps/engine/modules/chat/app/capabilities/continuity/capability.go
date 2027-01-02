// Package continuity keeps what earlier versions stored of the context of the
// ChatGPT conversations of tasks, which they compacted for a Codex host: a
// launch recovers it once, and a task that is gone loses it. Nothing is
// compacted any more. A launch over which no fence record stands leaves the
// store as it is. One turn is held over the recovery and over each removal, and
// no fence comes down before the recovery concluded.
package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

type failureCode string

func (c failureCode) Error() string {
	return string(c)
}

// errNoStore: the launch has no state directory, so no context store.
var errNoStore = failure.New(failure.Unavailable, "TASK_STATE_UNAVAILABLE")

// Deps are what the continuity of one launch needs of the outside.
type Deps struct {
	Store repoport.ContextStore
	// Tasks and Fences serve a start and the close of a task.
	Tasks  repoport.ContextTasks
	Fences clientport.ContextFences
	// Traces is what the summary turns recorded.
	Traces repoport.ContextTraces
	Clock  clock.Clock
	IDs    clientport.ContextIDs
	// Records keeps what a start concluded.
	Records repoport.ContextRecoveries
}

// Capability is the continuity of one launch. A nil one is of a launch that has
// no store: it recovers nothing and concludes nothing.
type Capability struct {
	deps Deps

	// turn is held over the one recovery and over each removal: a recovery that
	// read a context before its removal would raise a fence nobody lowers.
	turn      chan struct{}
	attempted bool
	// fence is written once, before concluded is closed; a connector start
	// reads it while a recovery may still run.
	fence     session.Fence
	concluded chan struct{}
	// follow says that fences come down again. The turn guards it, which
	// everything that lowers one holds.
	follow bool
}

// New recovers contexts where the fence records ask for it.
func New(deps Deps) *Capability {
	return &Capability{
		deps:      deps,
		turn:      make(chan struct{}, 1),
		concluded: make(chan struct{}),
	}
}

// take waits for the turn, and returns its end.
func (c *Capability) take(ctx context.Context) (release func(), err error) {
	select {
	case c.turn <- struct{}{}:
		return func() { <-c.turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// No fence comes down by itself before the recovery concluded. A fence record
// is also what makes the next launch look into the store: with the last one
// lowered before every missing one was raised, a start that ends in between
// would leave a summary that may still run without its fence for good. The
// reconciliation raises first and then takes down whatever is over, so nothing
// is lost by the wait.

// lower takes a fence down. One that cannot be lowered stays up: fail closed.
func (c *Capability) lower(ctx context.Context, operationID string) {
	if c.follow {
		_ = c.deps.Fences.Lower(context.WithoutCancel(ctx), operationID)
	}
}

// release takes down every fence of a task that is gone.
func (c *Capability) release(ctx context.Context, taskID string) {
	if c.follow {
		_ = c.deps.Fences.Release(context.WithoutCancel(ctx), taskID)
	}
}
