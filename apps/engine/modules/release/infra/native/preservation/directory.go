//go:build darwin || linux

package preservation

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/descriptor"
)

// Make an unpredictable private directory and retain it before exposing
// the requested name. Never enter an existing destination, not even an
// empty directory. Any partial tree remains inside the private wrapper.
func newDirectory(parent int, name string, check func() error) (*os.File, error) {
	if !validWriteName(name) || check == nil {
		return nil, errInventory
	}
	temp, err := descriptor.Name(".building-", 16, "")
	if err != nil {
		return nil, err
	}
	if err = check(); err != nil {
		return nil, err
	}
	if err = unix.Mkdirat(parent, temp, 0700); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(parent, temp, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	fail := func(err error) (*os.File, error) { return nil, errors.Join(errInventory, err, f.Close()) }
	initial, ok := descriptor.Named(parent, temp, fd)
	if !ok || !capacityParent(initial, initial) {
		return fail(errInventory)
	}
	if err = check(); err != nil {
		return fail(err)
	}
	if err = publishDirectory(parent, temp, name); err != nil {
		return fail(err)
	}
	current, ok := descriptor.Named(parent, name, fd)
	if !ok || !capacityParent(current, initial) {
		return fail(errInventory)
	}
	if err = check(); err != nil {
		return fail(err)
	}
	return f, nil
}

// Each open directory stays private until all children have been synced.
// Its final mode and metadata are recorded only at that point.
type outputFolder struct {
	f          *os.File
	parent     int
	name, path string
	initial    unix.Stat_t
	mode       uint32
	index      int
}

type destination struct {
	ctx      context.Context
	parent   *os.File
	name     string
	guard    func() error
	folders  []outputFolder
	saved    []entry
	settings string
}

func (d *destination) check() error {
	if d.guard == nil || d.parent == nil || d.ctx == nil {
		return errInventory
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	if err := d.guard(); err != nil {
		return err
	}
	for _, dir := range d.folders {
		current, ok := descriptor.Named(dir.parent, dir.name, int(dir.f.Fd()))
		if !ok || !capacityParent(current, dir.initial) {
			return errInventory
		}
	}
	return d.ctx.Err()
}

func (d *destination) close() error {
	var err error
	for len(d.folders) > 0 {
		n := len(d.folders) - 1
		err = errors.Join(err, d.folders[n].f.Close())
		d.folders = d.folders[:n]
	}
	return err
}

func (d *destination) complete() error {
	if err := d.check(); err != nil {
		return err
	}
	n := len(d.folders) - 1
	dir := d.folders[n]
	fd := int(dir.f.Fd())
	if err := unix.Fchmod(fd, dir.mode); err != nil {
		return err
	}
	if err := dir.f.Sync(); err != nil {
		return err
	}
	info, ok := descriptor.Named(dir.parent, dir.name, fd)
	if !ok || !descriptor.Same(dir.initial, info) || uint32(info.Mode)&07777 != dir.mode || info.Uid != dir.initial.Uid || info.Gid != dir.initial.Gid {
		return errInventory
	}
	d.saved[dir.index].stat = info
	d.folders = d.folders[:n]
	return errors.Join(dir.f.Close(), d.check())
}

// parentOf follows the preflight depth-first order. No traversal through
// an already completed sibling (including any symlink) is possible.
func (d *destination) parentOf(path string) (int, string, error) {
	if err := d.check(); err != nil {
		return -1, "", err
	}
	if path == "" {
		if len(d.saved) != 0 || !validWriteName(d.name) {
			return -1, "", errInventory
		}
		return int(d.parent.Fd()), d.name, nil
	}
	parent := filepath.Dir(path)
	if parent == "." {
		parent = ""
	}
	for len(d.folders) > 0 {
		above := d.folders[len(d.folders)-1]
		if above.path == parent {
			return int(above.f.Fd()), filepath.Base(path), nil
		}
		if err := d.complete(); err != nil {
			return -1, "", err
		}
	}
	return -1, "", errInventory
}

func (d *destination) directory(item entry) error {
	parent, name, err := d.parentOf(item.path)
	if err != nil {
		return err
	}
	f, err := newDirectory(parent, name, d.check)
	if err != nil {
		return err
	}
	info, err := descriptor.Stat(int(f.Fd()))
	if err != nil {
		return errors.Join(err, f.Close())
	}
	d.folders = append(d.folders, outputFolder{f: f, parent: parent, name: name, path: item.path, initial: info, mode: uint32(item.stat.Mode) & 07777, index: len(d.saved)})
	d.saved = append(d.saved, entry{path: item.path})
	return d.check()
}

func (d *destination) finish() error {
	for len(d.folders) > 0 {
		if err := d.complete(); err != nil {
			return err
		}
	}
	if len(d.saved) == 0 {
		return errInventory
	}
	if err := d.parent.Sync(); err != nil {
		return err
	}
	return d.check()
}
