//go:build darwin || linux

package descriptor

import (
	"context"
	"time"

	"golang.org/x/sys/unix"
)

// between is how often a lock that a predecessor holds is tried again.
const between = 25 * time.Millisecond

// Flock takes the lock of an open file without blocking on it. Within a wait
// for a predecessor it tries again while another holds it. It answers what the
// lock answered last, so that a holder which stays is reported as a holder and
// not as time that ran out.
func Flock(ctx context.Context, fd, how int) error {
	for {
		err := unix.Flock(fd, how|unix.LOCK_NB)
		until, waits := ctx.Value(predecessorKey{}).(time.Time)
		if !Held(err) || !waits || !time.Now().Before(until) {
			return err
		}
		pause := time.NewTimer(between)
		select {
		case <-ctx.Done():
			pause.Stop()
			return err
		case <-pause.C:
		}
	}
}
