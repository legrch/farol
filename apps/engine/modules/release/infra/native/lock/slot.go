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
type Slot struct{ lease Lease }

func newSlot(file *os.File, pinned fingerprint, until time.Time, inherited bool) *Slot {
	return &Slot{lease: Lease{owner: &owner{file: file, filePin: pinned, until: until, gate: make(chan struct{}, 1), lent: inherited}}}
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
		held = newSlot(os.NewFile(uintptr(other), "Applications"), info, r.until, false)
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

func verifySlot(r *runner) error {
	return r.control(r.o.file, func(fd int) error {
		p, err := r.held(fd)
		if err != nil {
			return err
		}
		if !p.sameParent(r.o.filePin) {
			return refusal("lock_parent_changed")
		}
		return nil
	})
}

// Retain holds the same open description through the initiator's final checks.
// The retained owner cannot be lent or retained again, and never extends the
// original deadline. Close releases only its own duplicate.
func (s *Slot) Retain(ctx context.Context) (*Slot, error) {
	if s == nil {
		return nil, refusal("lock_input")
	}
	var held *Slot
	err := s.lease.run(ctx, func(r *runner) error {
		if r.o.lent {
			return refusal("lock_input")
		}
		if err := verifySlot(r); err != nil {
			return err
		}
		if err := r.control(r.o.file, func(fd int) error {
			duplicate, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 3)
			if err != nil {
				return native(err)
			}
			held = newSlot(os.NewFile(uintptr(duplicate), "Applications"), r.o.filePin, r.until, true)
			return nil
		}); err != nil {
			return err
		}
		return verifySlot(r)
	})
	if err != nil {
		if held != nil {
			return nil, combine(err, held.Close())
		}
		return nil, err
	}
	return held, nil
}

func (s *Slot) Verify(ctx context.Context) error {
	if s == nil {
		return refusal("lock_input")
	}
	return s.lease.run(ctx, verifySlot)
}

func (s *Slot) Close() error {
	if s == nil {
		return refusal("lock_input")
	}
	return s.lease.Close()
}
