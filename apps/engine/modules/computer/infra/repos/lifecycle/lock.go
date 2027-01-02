package lifecycle

import (
	"context"
	"errors"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	"github.com/legrch/farol/pkg/descriptor"
)

const (
	// A lock that was just released can look taken for up to 35 ms (measured)
	// while a child that is starting holds a copy of the descriptor, so a
	// caller that waits for nobody still asks again for a tenth of a second.
	released = 100 * time.Millisecond
	between  = 25 * time.Millisecond
)

// lease gives the lock up once. It holds the bare descriptor: nothing that the
// collector finalizes may own the lock, so a lease that is dropped keeps it
// until the process ends.
type lease struct {
	once sync.Once
	fd   int
	err  error
}

func (l *lease) Release() error {
	l.once.Do(func() { l.err = unix.Close(l.fd) })
	return l.err
}

// LockLifetime is the proof about other processes: a member holds it shared for as long
// as it lives, and the kernel drops it when the member dies, however it dies.
// Every failure to take it answers that the lifetime is not verified.
func (r *Repo) LockLifetime(ctx context.Context, p repoport.LockLifetimeParams) (repoport.LifetimeLock, error) {
	if err := r.EnsureDirectory(); err != nil {
		return nil, err
	}
	if p.Wait <= 0 {
		p.Wait = released
	}
	how := unix.LOCK_SH
	if p.Exclusive {
		how = unix.LOCK_EX
	}
	for deadline := time.Now().Add(p.Wait); ; {
		fd, err := r.take(how)
		if err == nil {
			return &lease{fd: fd}, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) || !time.Now().Before(deadline) {
			return nil, lifecycle.Unverified(err)
		}
		timer := time.NewTimer(between)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, lifecycle.Unverified(ctx.Err())
		case <-timer.C:
		}
	}
}

// take opens the lock file anew, locks it without waiting and judges it.
func (r *Repo) take(how int) (locked int, err error) {
	locked = -1
	err = r.in(unix.O_NOFOLLOW, func(dir int) error {
		fd, err := unix.Openat(dir, lifecycle.Lock, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600)
		if err != nil {
			return err
		}
		if err := unix.Flock(fd, how|unix.LOCK_NB); err != nil {
			return errors.Join(err, unix.Close(fd))
		}
		info, err := descriptor.Stat(fd)
		if err != nil || !descriptor.Plain(info) {
			return errors.Join(domain.ErrLifecycleLock, err, unix.Close(fd))
		}
		locked = fd
		return nil
	})
	if err != nil && locked >= 0 {
		return -1, errors.Join(err, unix.Close(locked))
	}
	return locked, err
}
