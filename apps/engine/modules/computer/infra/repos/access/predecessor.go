package access

import (
	"context"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/pkg/descriptor"
)

// Predecessor is whoever may still hold the store below Root.
type Predecessor struct {
	Root string
}

func (Predecessor) IsStoreHeld(err error) bool {
	return descriptor.Held(err)
}

// AwaitStore waits, at most patience, while another holds the lock of the store below
// root, and takes nothing. The context it answers waits for a predecessor until
// that same time, so that the later locks do not add up. A start asks it before
// it holds a lock that a predecessor needs in order to end. It reports only a
// holder that stays: whatever else is wrong is for the opening to say.
func (p Predecessor) AwaitStore(ctx context.Context, patience time.Duration) (context.Context, error) {
	ctx = descriptor.AwaitPredecessor(ctx, time.Now().Add(patience))
	fd, err := unix.Open(filepath.Join(p.Root, disk.LockName), unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return ctx, nil
	}
	err = descriptor.Flock(ctx, fd, unix.LOCK_EX)
	_ = unix.Close(fd)
	if descriptor.Held(err) {
		return ctx, fault.Refuse(err)
	}
	return ctx, nil
}
