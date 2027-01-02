package lifecycle

import (
	"context"
	"fmt"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// A relaunch starts an engine while the one before still ends.

// predecessorPatience is how long a start waits for the engine before it, for
// all its locks together. The launch root's owner waits as long for members, the
// first thing a fresh start asks, so the two do not add up. The desktop gives a
// start fifteen seconds.
const predecessorPatience = 5 * time.Second

// another is what a start says of a predecessor that stays.
const another = "another Farol is running with this profile"

// Relaunch begins once the predecessor has let go of the store. A fresh start
// holds the launch root alone while it runs, and the predecessor needs that
// root to confirm its halt: waiting for the store while holding it would have
// each wait for the other. The rest is Begin's.
func (s *Capability) Relaunch(ctx context.Context, before repoport.Predecessor, fresh, drained bool,
	start func(context.Context) error, stop func(context.Context, bool) (bool, error)) error {
	ctx, err := before.AwaitStore(ctx, predecessorPatience)
	if err == nil {
		err = s.Begin(ctx, fresh, drained, start, stop)
	}
	if before.IsStoreHeld(err) {
		return fmt.Errorf("%s: %w", another, err)
	}
	return err
}
