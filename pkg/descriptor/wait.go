package descriptor

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"
)

type predecessorKey struct{}

// AwaitPredecessor says that what starts under ctx may meet the locks of the
// process before it, which is still ending, and until when it waits for them:
// one time for all of them, so that the waits cannot add up.
func AwaitPredecessor(ctx context.Context, until time.Time) context.Context {
	return context.WithValue(ctx, predecessorKey{}, until)
}

// Held says that a lock was refused because another process holds it.
func Held(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK)
}

// HeldBy names the holder in a refusal that another's lock caused, and leaves
// every other error as it is.
func HeldBy(err error, holder string) error {
	if Held(err) {
		return fmt.Errorf("%s: %w", holder, err)
	}
	return err
}
