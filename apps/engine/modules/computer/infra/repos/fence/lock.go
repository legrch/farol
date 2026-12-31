package fence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

const (
	// A lock that was just released can look taken for up to 35 ms (measured)
	// while a child that is starting holds a copy of the descriptor. A tenth of
	// a second of short attempts passes that; a real holder is still refused.
	attempts = 21
	pause    = 5 * time.Millisecond
	// between is how often a held mutation lock is tried again.
	between = 25 * time.Millisecond
)

// lease gives a lock up once, whatever the release answered.
type lease struct {
	once    sync.Once
	release func() error
	err     error
}

func (l *lease) Release() error {
	l.once.Do(func() { l.err = l.release() })
	return l.err
}

func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Admission takes the shared or the exclusive lock on the admission file. The
// lock belongs to this descriptor, so two holders in one process exclude each
// other too, and the kernel drops it when its holder dies.
func (r *Repo) Admission(ctx context.Context, exclusive bool) (repo.FenceLock, bool, error) {
	if err := os.MkdirAll(r.directory, 0o700); err != nil {
		return nil, false, err
	}
	var named unix.Stat_t
	if err := unix.Lstat(r.directory, &named); err != nil {
		return nil, false, err
	}
	if uint32(named.Mode)&unix.S_IFMT != unix.S_IFDIR || !descriptor.Owned(named) {
		return nil, false, domain.ErrFenceLock
	}
	how := unix.LOCK_SH
	if exclusive {
		how = unix.LOCK_EX
	}
	for attempt := 1; ; attempt++ {
		fd, err := r.take(how)
		if errors.Is(err, unix.EWOULDBLOCK) {
			if attempt == attempts {
				return nil, true, nil
			}
			if err := wait(ctx, pause); err != nil {
				return nil, false, err
			}
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if !regular(fd) {
			return nil, false, errors.Join(domain.ErrFenceLock, unix.Close(fd))
		}
		// The lease closes over the bare descriptor: nothing that the collector
		// finalizes may own the lock.
		return &lease{release: func() error { return unix.Close(fd) }}, false, nil
	}
}

// take opens the admission file anew and locks it without waiting.
func (r *Repo) take(how int) (locked int, err error) {
	locked = -1
	err = r.in(func(dir int) error {
		var err error
		locked, err = takeAt(dir, how)
		return err
	})
	if err != nil && locked >= 0 {
		return -1, errors.Join(err, unix.Close(locked))
	}
	return locked, err
}

func takeAt(dir, how int) (int, error) {
	fd, err := unix.Openat(dir, fence.Admission, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return -1, err
	}
	if err := unix.Flock(fd, how|unix.LOCK_NB); err != nil {
		return -1, errors.Join(err, unix.Close(fd))
	}
	return fd, nil
}

// Within is the clock of the fence's owner.
func (r *Repo) Within(ctx context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, limit)
}

// Mutation makes the directory that only one raise at a time can make. It is
// removed by its holder alone: a holder that died leaves it, and every later
// raise and drain is refused.
func (r *Repo) Mutation(ctx context.Context, limit time.Duration) (repo.FenceLock, error) {
	if err := r.safe(); err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(limit); ; {
		err := unix.Mkdir(r.mutation, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.EEXIST) {
			return nil, err
		}
		if !time.Now().Before(deadline) {
			return nil, domain.ErrFenceHeld
		}
		if err := wait(ctx, between); err != nil {
			return nil, err
		}
	}
	held := &lease{release: func() error {
		if err := unix.Rmdir(r.mutation); err != nil {
			return err
		}
		return r.syncRoot()
	}}
	if err := r.syncRoot(); err != nil {
		return nil, errors.Join(err, held.Release())
	}
	return held, nil
}

// Held says whether the mutation directory stands.
func (r *Repo) Held() (bool, error) {
	var info unix.Stat_t
	switch err := unix.Lstat(r.mutation, &info); {
	case errors.Is(err, unix.ENOENT):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

// Reclaim removes the mutation directory only when it is one empty directory.
func (r *Repo) Reclaim() error {
	switch err := unix.Rmdir(r.mutation); {
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTEMPTY), errors.Is(err, unix.EEXIST), errors.Is(err, unix.ENOTDIR):
		return nil
	case err != nil:
		return err
	}
	return fence.Doubtful(r.syncRoot())
}

// safe makes the launch root and refuses one that others can reach or that is
// reached through a link.
func (r *Repo) safe() error {
	if err := os.MkdirAll(r.root, 0o700); err != nil {
		return err
	}
	var info unix.Stat_t
	if err := unix.Lstat(r.root, &info); err != nil {
		return err
	}
	if uint32(info.Mode)&unix.S_IFMT != unix.S_IFDIR || !descriptor.Owned(info) {
		return domain.ErrFenceUnsafe
	}
	if canonical, err := filepath.EvalSymlinks(r.root); err != nil || canonical != r.root {
		return domain.ErrFenceUnsafe
	}
	return nil
}

func (r *Repo) syncRoot() error {
	fd, err := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	return errors.Join(r.sync(fd), unix.Close(fd))
}
