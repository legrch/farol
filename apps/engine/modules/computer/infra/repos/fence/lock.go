package fence

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/pkg/descriptor"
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

// LockAdmission takes the shared or the exclusive lock on the admission file. The
// lock belongs to this descriptor, so two holders in one process exclude each
// other too, and the kernel drops it when its holder dies.
func (r *Repo) LockAdmission(ctx context.Context, exclusive bool) (*repoport.LockAdmissionResult, error) {
	if err := os.MkdirAll(r.directory, 0o700); err != nil {
		return nil, err
	}
	var named unix.Stat_t
	if err := unix.Lstat(r.directory, &named); err != nil {
		return nil, err
	}
	if uint32(named.Mode)&unix.S_IFMT != unix.S_IFDIR || !descriptor.Owned(named) {
		return nil, domain.ErrFenceLock
	}
	how := unix.LOCK_SH
	if exclusive {
		how = unix.LOCK_EX
	}
	for attempt := 1; ; attempt++ {
		fd, err := r.take(how)
		if errors.Is(err, unix.EWOULDBLOCK) {
			if attempt == attempts {
				return &repoport.LockAdmissionResult{
					Lock: nil,
					Busy: true,
				}, nil
			}
			if err := wait(ctx, pause); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if !regular(fd) {
			return nil, errors.Join(domain.ErrFenceLock, unix.Close(fd))
		}
		// The lease closes over the bare descriptor: nothing that the collector
		// finalizes may own the lock.
		return &repoport.LockAdmissionResult{
			Lock: &lease{release: func() error { return unix.Close(fd) }},
			Busy: false,
		}, nil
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

// BoundWait is the clock of the fence's owner.
func (r *Repo) BoundWait(ctx context.Context, limit time.Duration) *repoport.BoundWaitResult {
	bounded, cancel := context.WithTimeout(ctx, limit)
	return &repoport.BoundWaitResult{
		Context: bounded,
		Cancel:  cancel,
	}
}

// HasMutationLock says whether the mutation directory stands.
func (r *Repo) HasMutationLock() (bool, error) {
	var info unix.Stat_t
	switch err := unix.Lstat(r.mutation, &info); {
	case errors.Is(err, unix.ENOENT):
		return false, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

// ReclaimMutationLock removes the mutation directory only when it is one empty directory.
func (r *Repo) ReclaimMutationLock() error {
	switch err := unix.Rmdir(r.mutation); {
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTEMPTY), errors.Is(err, unix.EEXIST), errors.Is(err, unix.ENOTDIR):
		return nil
	case err != nil:
		return err
	}
	return fence.Doubtful(r.syncRoot())
}

func (r *Repo) syncRoot() error {
	fd, err := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	return errors.Join(r.sync(fd), unix.Close(fd))
}
