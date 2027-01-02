package access

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

const stateName = "computer-access.json"
const lockName = "computer-access.lock"

type disk struct {
	root          string
	dir           int
	lock          int
	identity      unix.Stat_t
	lockIdentity  unix.Stat_t
	syncDirectory func(int) error
	syncSnapshot  func(int) error
	publishMark   func(dir int, temporary, name string) error
	cleanup       nativeCleanup
	cleanupErr    error
	closeErr      error
	closed        bool
}

// private binds the descriptor predicate to the effective uid read at each call.
func private(s unix.Stat_t, kind uint32, mode uint32) bool {
	return descriptor.Private(s, kind, mode, uint32(os.Geteuid()))
}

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
	fd, err := unix.Open(filepath.Join(p.Root, lockName), unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return ctx, nil
	}
	err = descriptor.Flock(ctx, fd, unix.LOCK_EX)
	_ = unix.Close(fd)
	if descriptor.Held(err) {
		return ctx, refuse(err)
	}
	return ctx, nil
}

// openDiskWithin waits for the lock as long as ctx waits for a predecessor.
func openDiskWithin(ctx context.Context, root string, cleanup nativeCleanup) (*disk, error) {
	if !absolute(root) {
		return nil, unavailable()
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil || canonical != root {
		return nil, refuse(err)
	}
	dir, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, refuse(err)
	}
	d := &disk{
		root:          root,
		dir:           dir,
		lock:          -1,
		syncDirectory: unix.Fsync,
		syncSnapshot:  unix.Fsync,
		publishMark:   descriptor.RenameNew,
		cleanup:       cleanup,
	}
	fail := func(primary error) (*disk, error) {
		return nil, refuse(primary, d.close())
	}
	if d.identity, err = descriptor.Stat(dir); err != nil || !private(d.identity, unix.S_IFDIR, 0700) {
		return fail(refuse(err))
	}
	flags := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	d.lock, err = unix.Openat(dir, lockName, flags|unix.O_CREAT, 0600)
	if err != nil {
		return fail(refuse(err))
	}
	if d.lockIdentity, err = descriptor.Stat(d.lock); err != nil || !private(d.lockIdentity, unix.S_IFREG, 0600) {
		return fail(refuse(err))
	}
	err = descriptor.Flock(ctx, d.lock, unix.LOCK_EX)
	if err != nil {
		return fail(refuse(err))
	}
	if err = d.check(); err != nil {
		return fail(err)
	}
	return d, nil
}
func (d *disk) check() error {
	if d.closed || d.dir < 0 || d.lock < 0 || d.cleanupErr != nil {
		return refuse(d.cleanupErr, d.closeErr)
	}
	var named, lock unix.Stat_t
	current, err := descriptor.Stat(d.dir)
	if err != nil || !descriptor.Same(current, d.identity) || !private(current, unix.S_IFDIR, 0700) {
		return refuse(err)
	}
	if err = unix.Lstat(d.root, &named); err != nil || !descriptor.Same(named, d.identity) || !private(named, unix.S_IFDIR, 0700) {
		return refuse(err)
	}
	current, err = descriptor.Stat(d.lock)
	if err != nil || !descriptor.Same(current, d.lockIdentity) || !private(current, unix.S_IFREG, 0600) {
		return refuse(err)
	}
	if err = unix.Fstatat(d.dir, lockName, &lock, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Same(lock, d.lockIdentity) || !private(lock, unix.S_IFREG, 0600) {
		return refuse(err)
	}
	canonical, err := filepath.EvalSymlinks(d.root)
	if err != nil || canonical != d.root {
		return refuse(err)
	}
	return nil
}
func (d *disk) close() error {
	if d.closed {
		return d.closeErr
	}
	d.closed = true
	failures := d.cleanupErr
	// A close attempt consumes the original description, even when its receipt
	// fails. Never retry a saved integer that the OS may already have reused.
	for _, owned := range []*int{&d.lock, &d.dir} {
		fd := *owned
		*owned = -1
		if fd >= 0 {
			if err := d.cleanup.fd(fd); err != nil {
				failures = errors.Join(failures, refuse(err))
			}
		}
	}
	if failures != nil {
		d.closeErr = refuse(failures)
	}
	return d.closeErr
}
func (d *disk) read() (raw []byte, err error) {
	if err = d.check(); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(d.dir, stateName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, refuse(err)
	}
	f := os.NewFile(uintptr(fd), stateName)
	defer func() {
		if closed := d.closeFile(f); closed != nil {
			raw, err = nil, refuse(err, closed)
		}
	}()
	before, err := descriptor.Stat(fd)
	if err != nil || !private(before, unix.S_IFREG, 0600) || before.Size < 1 || before.Size > maxReadStateBytes {
		return nil, refuse(err)
	}
	raw, err = limit.Read(f, maxReadStateBytes)
	if err != nil {
		return nil, refuse(err)
	}
	after, err := descriptor.Stat(fd)
	var named unix.Stat_t
	// Reading may change atime; only authority-relevant metadata must remain stable.
	if err != nil || !descriptor.Stable(before, after) {
		return nil, refuse(err)
	}
	if err = unix.Fstatat(d.dir, stateName, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return nil, refuse(err)
	}
	if err = d.check(); err != nil {
		return nil, err
	}
	return raw, nil
}

func digest(raw []byte) [32]byte {
	return sha256.Sum256(raw)
}
