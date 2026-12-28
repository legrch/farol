//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/pkg/descriptor"
)

// Drain is the execution fence of a single, synchronous offline update.
// It never creates a launch root, reclaims a previous lock or waits for a
// running tool. Both exclusions use the same names as the live owner.
type Drain struct {
	*Repo
	profile                                      func() error
	publish                                      func(int, string, string) error
	rootFD, mutationFD, directoryFD, admissionFD int
	started                                      bool
}

// ForClosedDrain binds the profile and MCP lifetime checks. A missing
// check is not evidence that the corresponding owner was acquired.
func ForClosedDrain(root string, profile, lifetime func() error) (*Drain, error) {
	if profile == nil || lifetime == nil {
		return nil, domain.ErrOwner
	}
	return ForDrain(root, func() error { return errors.Join(profile(), lifetime()) })
}

// ForDrain leaves acquisition to the ordinary fence service. The caller
// already holds the profile and checks it before any directory is created.
func ForDrain(root string, profile func() error) (*Drain, error) {
	if profile == nil {
		return nil, domain.ErrOwner
	}
	r, err := New(root)
	if err != nil {
		return nil, err
	}
	d := &Drain{Repo: r, profile: profile, publish: descriptor.RenameNew, rootFD: -1, mutationFD: -1, directoryFD: -1, admissionFD: -1}
	// Read the markers under the same directory as the admission lock.
	// Each listing gets its own cursor, including repeated work checks.
	r.pinned = func() (int, error) {
		if err := d.Check(); err != nil {
			return -1, err
		}
		return unix.Openat(d.directoryFD, ".", readDirectory, 0)
	}
	return d, nil
}

const readDirectory = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

func sameEntry(parent int, name string, fd int, kind uint32) bool {
	info, ok := descriptor.Named(parent, name, fd)
	return ok && uint32(info.Mode)&unix.S_IFMT == kind && owned(info) && (kind == unix.S_IFDIR || info.Nlink == 1)
}

func (d *Drain) currentRoot() bool {
	resolved, err := filepath.EvalSymlinks(d.root)
	return err == nil && resolved == d.root && sameEntry(unix.AT_FDCWD, d.root, d.rootFD, unix.S_IFDIR)
}

func (d *Drain) mutationHeld() bool {
	return d.currentRoot() && sameEntry(d.rootFD, domain.Mutation, d.mutationFD, unix.S_IFDIR)
}

// Check compares all four names with their original open descriptions.
// In particular an exclusive lock on a displaced admission file is useless.
func (d *Drain) Check() error {
	if !d.mutationHeld() ||
		!sameEntry(d.rootFD, domain.Directory, d.directoryFD, unix.S_IFDIR) ||
		!sameEntry(d.directoryFD, domain.Admission, d.admissionFD, unix.S_IFREG) {
		return domain.ErrLock
	}
	return nil
}

// MutationDirectory lends an independent cursor on the exact empty lock
// created by this drain. A backup can identify that transient directory
// without hiding other entries by name or ever removing the lock.
func (d *Drain) MutationDirectory(ctx context.Context, current func(context.Context) error) (*os.File, error) {
	if d == nil || ctx == nil || current == nil || current(ctx) != nil || ctx.Err() != nil || d.Check() != nil {
		return nil, domain.ErrLock
	}
	fd, err := unix.Openat(d.mutationFD, ".", readDirectory, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), d.mutation)
	names, end := file.Readdirnames(1)
	if len(names) != 0 || !errors.Is(end, io.EOF) ||
		current(ctx) != nil || ctx.Err() != nil || !sameEntry(d.rootFD, domain.Mutation, fd, unix.S_IFDIR) || d.Check() != nil {
		return nil, errors.Join(domain.ErrLock, file.Close())
	}
	return file, nil
}

func (d *Drain) Mutation(ctx context.Context, limit time.Duration) (repo.FenceLock, error) {
	if d.started || limit != 0 || ctx.Err() != nil {
		return nil, domain.ErrLock
	}
	d.started = true
	root, err := unix.Open(d.root, readDirectory, 0)
	if err != nil {
		return nil, err
	}
	d.rootFD = root
	reject := func(err error) (repo.FenceLock, error) {
		d.rootFD = -1
		return nil, errors.Join(err, unix.Close(root))
	}
	// This check runs after opening the root so a replaced profile cannot
	// cause even the initial mutation directory to be created in its place.
	if err := d.profile(); err != nil {
		return reject(err)
	}
	if !d.currentRoot() || ctx.Err() != nil {
		return reject(domain.ErrUnsafe)
	}
	fd, err := d.publishMutation(ctx)
	if err != nil {
		return reject(err)
	}
	d.mutationFD = fd
	held := &lease{release: func() error {
		err := d.removeMutation()
		d.mutationFD, d.rootFD = -1, -1
		return domain.Doubtful(errors.Join(err, unix.Close(fd), unix.Close(root)))
	}}
	if err := d.sync(root); err != nil {
		return nil, errors.Join(err, held.Release())
	}
	if !d.mutationHeld() || ctx.Err() != nil {
		return nil, errors.Join(domain.ErrLock, held.Release())
	}
	return held, nil
}

// Keep an open witness before publishing the name a live owner can see.
// If that name is taken or replaced, never adopt or remove the other lock.
func (d *Drain) publishMutation(ctx context.Context) (int, error) {
	root := d.rootFD
	name, err := descriptor.Name(".drain-", 16, "")
	if err != nil {
		return -1, err
	}
	if err = unix.Mkdirat(root, name, 0700); err != nil {
		return -1, err
	}
	fd, err := unix.Openat(root, name, readDirectory, 0)
	if err != nil {
		return -1, domain.Doubtful(err)
	}
	reject := func(err error) (int, error) {
		// Only a private name still bound to the held directory is ours.
		if !sameEntry(root, name, fd, unix.S_IFDIR) {
			return -1, domain.Doubtful(errors.Join(err, domain.ErrLock, unix.Close(fd)))
		}
		cleanup := errors.Join(unix.Unlinkat(root, name, unix.AT_REMOVEDIR), d.sync(root), unix.Close(fd))
		if cleanup != nil {
			return -1, domain.Doubtful(errors.Join(err, cleanup))
		}
		return -1, err
	}
	if !d.currentRoot() || !sameEntry(root, name, fd, unix.S_IFDIR) || ctx.Err() != nil {
		return reject(domain.ErrLock)
	}
	if err := d.publish(root, name, domain.Mutation); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return reject(domain.ErrHeld)
		}
		return reject(err)
	}
	if !sameEntry(root, domain.Mutation, fd, unix.S_IFDIR) {
		return -1, domain.Doubtful(errors.Join(domain.ErrLock, unix.Close(fd)))
	}
	return fd, nil
}

func (d *Drain) removeMutation() error {
	if !d.mutationHeld() {
		return domain.ErrLock
	}
	if err := unix.Unlinkat(d.rootFD, domain.Mutation, unix.AT_REMOVEDIR); err != nil {
		return err
	}
	return d.sync(d.rootFD)
}

func (d *Drain) Admission(ctx context.Context, exclusive bool) (repo.FenceLock, bool, error) {
	if !exclusive || d.directoryFD >= 0 || !d.mutationHeld() || ctx.Err() != nil {
		return nil, false, domain.ErrLock
	}
	if err := d.profile(); err != nil {
		return nil, false, err
	}
	if !d.mutationHeld() || ctx.Err() != nil {
		return nil, false, domain.ErrLock
	}
	if err := unix.Mkdirat(d.rootFD, domain.Directory, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, false, err
	}
	dir, err := unix.Openat(d.rootFD, domain.Directory, readDirectory, 0)
	if err != nil {
		return nil, false, err
	}
	if !sameEntry(d.rootFD, domain.Directory, dir, unix.S_IFDIR) || !d.mutationHeld() || ctx.Err() != nil {
		return nil, false, errors.Join(domain.ErrLock, unix.Close(dir))
	}
	fd, err := takeAt(dir, unix.LOCK_EX)
	if err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, true, unix.Close(dir)
		}
		return nil, false, errors.Join(err, unix.Close(dir))
	}
	d.directoryFD, d.admissionFD = dir, fd
	held := &lease{release: func() error {
		err := d.Check()
		d.directoryFD, d.admissionFD = -1, -1
		return errors.Join(err, unix.Close(fd), unix.Close(dir))
	}}
	if err := errors.Join(ctx.Err(), d.Check()); err != nil {
		return nil, false, errors.Join(err, held.Release())
	}
	return held, false, nil
}
