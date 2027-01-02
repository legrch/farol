//go:build darwin || linux

// Package disk keeps the records of the mutation journal in its private
// directory: the held descriptors, the writer lock, and the reads and writes
// below them.
package disk

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

const writerName = ".mutation-writer.lock"

type pin struct {
	fd      int
	parent  int
	name    string
	initial unix.Stat_t
}
type Disk struct {
	pins         []pin
	root         Root
	dir          int
	lock         int
	lockIdentity unix.Stat_t
	// opened is a private test seam that counts the records a start opens.
	opened func(key string)
}

func (d *Disk) add(parent int, name string) error {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fault.Unavailable()
	}
	s, err := descriptor.Stat(fd)
	if err != nil || uint32(s.Mode)&unix.S_IFMT != unix.S_IFDIR {
		_ = unix.Close(fd)
		return fault.Unavailable()
	}
	d.pins = append(d.pins, pin{
		fd:      fd,
		parent:  parent,
		name:    name,
		initial: s,
	})
	return nil
}
func OpenNative(ctx context.Context, root Root) (*Disk, error) {
	return openNativeMode(ctx, root, true)
}

func openNativeMode(ctx context.Context, root Root, createWriter bool) (*Disk, error) {
	if root.OwnerUID != uint32(os.Geteuid()) {
		return nil, fault.Unavailable()
	}
	d := &Disk{
		root: root,
		dir:  -1,
		lock: -1,
	}
	fail := func() (*Disk, error) { _ = d.Close(); return nil, fault.Unavailable() }
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fault.Unavailable()
	}
	s, err := descriptor.Stat(fd)
	if err != nil {
		_ = unix.Close(fd)
		return nil, fault.Unavailable()
	}
	d.pins = append(d.pins, pin{
		fd:      fd,
		parent:  -1,
		initial: s,
	})
	for _, name := range strings.Split(strings.TrimPrefix(root.Path, "/"), "/") {
		if d.add(d.pins[len(d.pins)-1].fd, name) != nil {
			return fail()
		}
	}
	r := d.pins[len(d.pins)-1]
	if uint64(r.initial.Dev) != root.Device || r.initial.Ino != root.Inode || !descriptor.Private(r.initial, unix.S_IFDIR, 0700, root.OwnerUID) {
		return fail()
	}
	if d.add(r.fd, "mutations") != nil {
		return fail()
	}
	child := d.pins[len(d.pins)-1]
	if !descriptor.Private(child.initial, unix.S_IFDIR, 0700, root.OwnerUID) {
		return fail()
	}
	d.dir = child.fd
	// The root and child were independently qualified; only this retained writer
	// lock may be created. No state root/child/file is created, repaired or swept.
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if createWriter {
		flags |= unix.O_RDWR | unix.O_CREAT
	}
	d.lock, err = unix.Openat(r.fd, writerName, flags, 0600)
	if err != nil {
		return fail()
	}
	d.lockIdentity, err = descriptor.Stat(d.lock)
	if err != nil || !descriptor.Private(d.lockIdentity, unix.S_IFREG, 0600, root.OwnerUID) || descriptor.Flock(ctx, d.lock, unix.LOCK_EX) != nil || d.Check() != nil {
		return fail()
	}
	return d, nil
}
func (d *Disk) Check() error {
	if d.dir < 0 || d.lock < 0 {
		return fault.Unavailable()
	}
	for _, p := range d.pins {
		current, err := descriptor.Stat(p.fd)
		if err != nil || !descriptor.Same(current, p.initial) || current.Mode != p.initial.Mode || current.Uid != p.initial.Uid {
			return fault.Unavailable()
		}
		if p.parent >= 0 {
			var named unix.Stat_t
			if unix.Fstatat(p.parent, p.name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(named, current) || named.Mode != current.Mode || named.Uid != current.Uid {
				return fault.Unavailable()
			}
		}
	}
	root := d.pins[len(d.pins)-2].fd
	current, err := descriptor.Stat(d.lock)
	var named unix.Stat_t
	if err != nil || !descriptor.Same(current, d.lockIdentity) || !descriptor.Private(current, unix.S_IFREG, 0600, d.root.OwnerUID) || unix.Fstatat(root, writerName, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(named, current) || !descriptor.Private(named, unix.S_IFREG, 0600, d.root.OwnerUID) {
		return fault.Unavailable()
	}
	return nil
}
func (d *Disk) Close() error {
	var err error
	if d.lock >= 0 {
		err = unix.Close(d.lock)
		d.lock = -1
	}
	for i := len(d.pins) - 1; i >= 0; i-- {
		err = errors.Join(err, unix.Close(d.pins[i].fd))
	}
	d.pins = nil
	d.dir = -1
	return err
}

// Borrow returns a copy of the held directory with the versions of the state
// root and of the mutations directory captured now. The copy owns no
// descriptor.
func (d *Disk) Borrow() (*Disk, error) {
	// Borrow the same descriptors. Capture current versions after the writer's
	// own allowed lock creation; identity/mode continuity was checked by ready.
	copy := *d
	copy.pins = slices.Clone(d.pins)
	for n := len(copy.pins) - 2; n < len(copy.pins); n++ {
		var err error
		copy.pins[n].initial, err = descriptor.Stat(copy.pins[n].fd)
		if err != nil {
			return nil, fault.Unavailable()
		}
	}
	return &copy, nil
}
func validKey(name string) bool {
	if len(name) != 69 || filepath.Base(name) != name || !strings.HasSuffix(name, ".json") {
		return false
	}
	for _, ch := range name[:64] {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

func (d *Disk) Read(key string) ([]byte, error) {
	if !validKey(key) || d.Check() != nil {
		return nil, fault.Unavailable()
	}
	fd, err := unix.Openat(d.dir, key, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) && d.Check() == nil {
			return nil, nil
		}
		return nil, fault.Unavailable()
	}
	f := os.NewFile(uintptr(fd), key)
	before, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(before, unix.S_IFREG, 0600, d.root.OwnerUID) || before.Size < 1 || before.Size > document.MaxRecordBytes {
		_ = f.Close()
		return nil, fault.Unavailable()
	}
	raw, readErr := limit.Read(f, document.MaxRecordBytes)
	after, statErr := descriptor.Stat(fd)
	var named unix.Stat_t
	nameErr := unix.Fstatat(d.dir, key, &named, unix.AT_SYMLINK_NOFOLLOW)
	closeErr := f.Close()
	if readErr != nil || statErr != nil || nameErr != nil || closeErr != nil || len(raw) != int(before.Size) || !descriptor.Stable(before, after) || !descriptor.Stable(after, named) || d.Check() != nil {
		return nil, fault.Unavailable()
	}
	return raw, nil
}

type staged struct {
	name    string
	version unix.Stat_t
}

func (d *Disk) stage(key string, raw []byte) (staged, error) {
	if !validKey(key) || len(raw) == 0 || len(raw) > document.MaxRecordBytes || d.Check() != nil {
		return staged{}, fault.Unavailable()
	}
	name, err := descriptor.Name("."+key+".tmp-", 8, "")
	if err != nil {
		return staged{}, fault.Unavailable()
	}
	fd, err := unix.Openat(d.dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return staged{}, fault.Unavailable()
	}
	f := os.NewFile(uintptr(fd), name)
	count, writeErr := f.Write(raw)
	syncErr := f.Sync()
	s, statErr := descriptor.Stat(fd)
	closeErr := f.Close()
	// An uncertain attempt retains its staging; no additional cleanup/undo pass.
	if writeErr != nil || count != len(raw) || syncErr != nil || statErr != nil || closeErr != nil || !descriptor.Private(s, unix.S_IFREG, 0600, d.root.OwnerUID) || s.Size != int64(len(raw)) || d.Check() != nil {
		return staged{}, fault.Unknown()
	}
	return staged{
		name:    name,
		version: s,
	}, nil
}
func (d *Disk) checkStage(s staged) error {
	var named unix.Stat_t
	if unix.Fstatat(d.dir, s.name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Stable(s.version, named) || !descriptor.Private(named, unix.S_IFREG, 0600, d.root.OwnerUID) {
		return fault.Unknown()
	}
	return nil
}
func (d *Disk) removeStage(s staged, links uint64) error {
	if d.Check() != nil {
		return fault.Unknown()
	}
	var named unix.Stat_t
	if unix.Fstatat(d.dir, s.name, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(s.version, named) || named.Mode != s.version.Mode || named.Uid != s.version.Uid || named.Size != s.version.Size || named.Mtim != s.version.Mtim || uint64(named.Nlink) != links {
		return fault.Unknown()
	}
	if unix.Unlinkat(d.dir, s.name, 0) != nil {
		return fault.Unknown()
	}
	return nil
}
func (d *Disk) Create(key string, raw []byte) error {
	s, err := d.stage(key, raw)
	if err != nil {
		return err
	}
	if d.Check() != nil || d.checkStage(s) != nil {
		return fault.Unknown()
	}
	if err = unix.Linkat(d.dir, s.name, d.dir, key, 0); err != nil {
		if errors.Is(err, unix.EEXIST) {
			if d.removeStage(s, 1) != nil || unix.Fsync(d.dir) != nil || d.Check() != nil {
				return fault.Unknown()
			}
			return fault.ErrExists
		}
		return fault.Unknown()
	}
	// Both links must still refer to exactly this attempt's owned inode.
	var named unix.Stat_t
	if unix.Fstatat(d.dir, key, &named, unix.AT_SYMLINK_NOFOLLOW) != nil || !descriptor.Same(s.version, named) || named.Nlink != 2 || d.removeStage(s, 2) != nil || unix.Fsync(d.dir) != nil || d.Check() != nil {
		return fault.Unknown()
	}
	observed, err := d.Read(key)
	if err != nil || !bytes.Equal(observed, raw) {
		return fault.Unknown()
	}
	return nil
}
func (d *Disk) Replace(key string, raw, previous []byte) error {
	s, err := d.stage(key, raw)
	if err != nil {
		return err
	}
	observed, err := d.Read(key)
	if err != nil || !bytes.Equal(observed, previous) || d.Check() != nil || d.checkStage(s) != nil {
		return fault.Unknown()
	}
	// One ordinary private-journal publication under the retained exclusive writer;
	// this is not workspace hash CAS and not protection against same-user attackers.
	if unix.Renameat(d.dir, s.name, d.dir, key) != nil || unix.Fsync(d.dir) != nil || d.Check() != nil {
		return fault.Unknown()
	}
	observed, err = d.Read(key)
	if err != nil || !bytes.Equal(observed, raw) {
		return fault.Unknown()
	}
	return nil
}
