//go:build darwin || linux

package lock

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// StartWithSlot lends the locked description to one synchronous child start.
// The child cannot lend the slot again. The callback may not reenter or close it.
func (s *Slot) StartWithSlot(ctx context.Context, start func(*os.File, Identity) error) error {
	if s == nil || start == nil {
		return refusal("lock_input")
	}
	return s.lease.run(ctx, func(r *runner) error {
		if r.o.lent {
			return refusal("lock_input")
		}
		return r.startChild(start, verifySlot)
	})
}

// InheritSlot accepts a duplicate of the parent's exclusive lock only.
// The caller retains the original descriptor and rechecks the named route.
func InheritSlot(ctx context.Context, parent Directory, borrowed *os.File, until time.Time) (*Slot, error) {
	if ctx == nil || !valid(parent) || borrowed == nil {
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
		return r.control(borrowed, func(candidate int) error {
			pin, err := r.held(candidate)
			if err != nil {
				return err
			}
			if !pin.sameParent(info) {
				return refusal("lock_parent_changed")
			}
			if err = probeSlot(fd); err != nil {
				return err
			}
			// A crossed description conflicts with the original holder. Reassert
			// only after an independent shared probe demonstrated exclusion.
			if err = r.check(); err != nil {
				return err
			}
			if err = unix.Flock(candidate, unix.LOCK_EX|unix.LOCK_NB); err != nil {
				return native(err)
			}
			duplicate, err := unix.FcntlInt(uintptr(candidate), unix.F_DUPFD_CLOEXEC, 3)
			if err != nil {
				return native(err)
			}
			held = newSlot(os.NewFile(uintptr(duplicate), "Applications"), info, r.until, true)
			return probeSlot(fd)
		})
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

func probeSlot(fd int) error {
	probe, err := unix.Openat(fd, ".", unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return native(err)
	}
	err = unix.Flock(probe, unix.LOCK_SH|unix.LOCK_NB)
	if e := unix.Close(probe); e != nil {
		return &Failure{Code: "lock_cleanup", Internal: true, Uncertain: true, cause: e}
	}
	if errors.Is(err, unix.EWOULDBLOCK) {
		return nil
	}
	if err != nil {
		return native(err)
	}
	return refusal("lock_input")
}
