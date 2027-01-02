// Package disk keeps the files of the access store in its private directory. It
// knows bytes, digests and file names, not their meaning, and decides nothing.
package disk

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

// The names of the snapshot and of the lock in the directory of the store. A
// successor waits for the lock, so LockName is known outside this package.
const stateName = "computer-access.json"
const LockName = "computer-access.lock"

// Disk is the held private directory of one store and its lock.
type Disk struct {
	root         string
	dir          int
	lock         int
	identity     unix.Stat_t
	lockIdentity unix.Stat_t
	operations   Operations
	cleanupErr   error
	closeErr     error
	closed       bool
}

// Operations are the native calls whose lost receipts the store must keep as
// uncertainty. A test that takes a receipt away must first do the real call on its
// own disposable file.
type Operations struct {
	SyncDirectory func(int) error
	SyncSnapshot  func(int) error
	PublishMark   func(dir int, temporary, name string) error
	CloseFD       func(int) error
	CloseFile     func(*os.File) error
}

// Native is the calls of the operating system.
func Native() Operations {
	return Operations{
		SyncDirectory: unix.Fsync,
		SyncSnapshot:  unix.Fsync,
		PublishMark:   descriptor.RenameNew,
		CloseFD:       unix.Close,
		CloseFile:     (*os.File).Close,
	}
}

// private binds the descriptor predicate to the effective uid read at each call.
func private(s unix.Stat_t, kind uint32, mode uint32) bool {
	return descriptor.Private(s, kind, mode, uint32(os.Geteuid()))
}

// Open takes the store below root. It waits for the lock as long as ctx waits
// for a predecessor.
func Open(ctx context.Context, root string, operations Operations) (*Disk, error) {
	if !document.Absolute(root) {
		return nil, fault.Unavailable()
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil || canonical != root {
		return nil, fault.Refuse(err)
	}
	dir, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fault.Refuse(err)
	}
	d := &Disk{
		root:       root,
		dir:        dir,
		lock:       -1,
		operations: operations,
	}
	fail := func(primary error) (*Disk, error) {
		return nil, fault.Refuse(primary, d.Close())
	}
	if d.identity, err = descriptor.Stat(dir); err != nil || !private(d.identity, unix.S_IFDIR, 0700) {
		return fail(fault.Refuse(err))
	}
	flags := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	d.lock, err = unix.Openat(dir, LockName, flags|unix.O_CREAT, 0600)
	if err != nil {
		return fail(fault.Refuse(err))
	}
	if d.lockIdentity, err = descriptor.Stat(d.lock); err != nil || !private(d.lockIdentity, unix.S_IFREG, 0600) {
		return fail(fault.Refuse(err))
	}
	err = descriptor.Flock(ctx, d.lock, unix.LOCK_EX)
	if err != nil {
		return fail(fault.Refuse(err))
	}
	if err = d.check(); err != nil {
		return fail(err)
	}
	return d, nil
}

func (d *Disk) check() error {
	if d.closed || d.dir < 0 || d.lock < 0 || d.cleanupErr != nil {
		return fault.Refuse(d.cleanupErr, d.closeErr)
	}
	var named, lock unix.Stat_t
	current, err := descriptor.Stat(d.dir)
	if err != nil || !descriptor.Same(current, d.identity) || !private(current, unix.S_IFDIR, 0700) {
		return fault.Refuse(err)
	}
	if err = unix.Lstat(d.root, &named); err != nil || !descriptor.Same(named, d.identity) || !private(named, unix.S_IFDIR, 0700) {
		return fault.Refuse(err)
	}
	current, err = descriptor.Stat(d.lock)
	if err != nil || !descriptor.Same(current, d.lockIdentity) || !private(current, unix.S_IFREG, 0600) {
		return fault.Refuse(err)
	}
	if err = unix.Fstatat(d.dir, LockName, &lock, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Same(lock, d.lockIdentity) || !private(lock, unix.S_IFREG, 0600) {
		return fault.Refuse(err)
	}
	canonical, err := filepath.EvalSymlinks(d.root)
	if err != nil || canonical != d.root {
		return fault.Refuse(err)
	}
	return nil
}

// Close releases the lock and the directory, once.
func (d *Disk) Close() error {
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
			if err := d.operations.CloseFD(fd); err != nil {
				failures = errors.Join(failures, fault.Refuse(err))
			}
		}
	}
	if failures != nil {
		d.closeErr = fault.Refuse(failures)
	}
	return d.closeErr
}

// Read is the bytes of the snapshot.
func (d *Disk) Read() (raw []byte, err error) {
	if err = d.check(); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(d.dir, stateName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fault.Refuse(err)
	}
	f := os.NewFile(uintptr(fd), stateName)
	defer func() {
		if closed := d.closeFile(f); closed != nil {
			raw, err = nil, fault.Refuse(err, closed)
		}
	}()
	before, err := descriptor.Stat(fd)
	if err != nil || !private(before, unix.S_IFREG, 0600) || before.Size < 1 || before.Size > document.MaxReadStateBytes {
		return nil, fault.Refuse(err)
	}
	raw, err = limit.Read(f, document.MaxReadStateBytes)
	if err != nil {
		return nil, fault.Refuse(err)
	}
	after, err := descriptor.Stat(fd)
	var named unix.Stat_t
	// Reading may change atime; only authority-relevant metadata must remain stable.
	if err != nil || !descriptor.Stable(before, after) {
		return nil, fault.Refuse(err)
	}
	if err = unix.Fstatat(d.dir, stateName, &named, unix.AT_SYMLINK_NOFOLLOW); err != nil || !descriptor.Stable(named, after) || !private(named, unix.S_IFREG, 0600) {
		return nil, fault.Refuse(err)
	}
	if err = d.check(); err != nil {
		return nil, err
	}
	return raw, nil
}

// Digest identifies the bytes of one stored file.
func Digest(raw []byte) [32]byte {
	return sha256.Sum256(raw)
}
