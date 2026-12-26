//go:build darwin || linux

package lock

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// Slot protects the sole Farol.app name in a verified Applications directory.
// The caller owns the route and rechecks its named parents. This separate open
// description survives any bundle exchange and never locks the borrowed fd.
type Slot struct {
	file   *os.File
	pinned fingerprint
	until  time.Time
}

// AcquireSlot does not create per-user files in a shared installation.
// The caller supplies the Applications parent already admitted by the route.
func AcquireSlot(ctx context.Context, parent Directory, until time.Time) (*Slot, error) {
	if ctx == nil || !valid(parent) {
		return nil, refusal("lock_input")
	}
	r := runner{o: &owner{}, ctx: ctx, until: bound(ctx, until)}
	var held *Slot
	err := r.control(parent.File, func(fd int) error {
		info, err := r.held(fd)
		if err != nil {
			return err
		}
		if info.identity() != parent.Identity || info.mode&unix.S_IFMT != unix.S_IFDIR {
			return refusal("lock_parent_changed")
		}
		other, err := unix.Openat(fd, ".", unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return native(err)
		}
		held = &Slot{file: os.NewFile(uintptr(other), "Applications"), pinned: info, until: until}
		if err = r.check(); err != nil {
			return err
		}
		if err = unix.Flock(other, unix.LOCK_EX|unix.LOCK_NB); errors.Is(err, unix.EWOULDBLOCK) {
			return refusal("update_busy")
		}
		return native(err)
	})
	if err == nil {
		err = held.Verify(ctx)
	}
	if err != nil {
		if held != nil {
			return nil, combine(err, held.Close())
		}
		return nil, err
	}
	return held, nil
}

func (s *Slot) Verify(ctx context.Context) error {
	if s == nil || s.file == nil || ctx == nil {
		return refusal("lock_input")
	}
	r := runner{o: &owner{}, ctx: ctx, until: bound(ctx, s.until)}
	return r.control(s.file, func(fd int) error {
		p, err := r.held(fd)
		if err != nil {
			return err
		}
		if !p.sameParent(s.pinned) {
			return refusal("lock_parent_changed")
		}
		return nil
	})
}

func (s *Slot) Close() error {
	if s == nil || s.file == nil {
		return refusal("lock_input")
	}
	if err := s.file.Close(); err != nil {
		return &Failure{Code: "lock_cleanup", Internal: true, Uncertain: true, cause: err}
	}
	return nil
}
