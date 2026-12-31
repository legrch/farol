package lifecycle

import (
	"context"
	"time"
)

// A relaunch starts an engine while the one before still ends.

// predecessorPatience is how long a start waits for the engine before it, for
// all its locks together. The launch root's owner waits as long for members, the
// first thing a fresh start asks, so the two do not add up. The desktop gives a
// start fifteen seconds.
const predecessorPatience = 5 * time.Second

// another is what a start says of a predecessor that stays.
const another = "another Farol is running with this profile"

// Predecessor is the engine before a start, as this layer, which may not sleep
// by itself, is given it to wait for.
type Predecessor struct {
	// Root is where the store that it holds lies.
	Root string
	// Await waits until the store below root is let go, at most patience. What it
	// answers bounds by the same time every later wait for a lock under it.
	Await func(ctx context.Context, root string, patience time.Duration) (context.Context, error)
	// HeldBy names the holder in a refusal that another's lock caused.
	HeldBy func(err error, holder string) error
}

// Relaunch begins once the predecessor has let go of the store. A fresh start
// holds the launch root alone while it runs, and the predecessor needs that
// root to confirm its halt: waiting for the store while holding it would have
// each wait for the other. The rest is Begin's.
func (s *Capability) Relaunch(ctx context.Context, before Predecessor, fresh, drained bool,
	start func(context.Context) error, stop func(context.Context, bool) (bool, error)) error {
	ctx, err := before.Await(ctx, before.Root, predecessorPatience)
	if err != nil {
		return before.HeldBy(err, another)
	}
	err = s.Begin(ctx, fresh, drained, start, stop)
	return before.HeldBy(err, another)
}
