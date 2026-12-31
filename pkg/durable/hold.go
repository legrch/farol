//go:build darwin || linux

package durable

import (
	"errors"
	"os"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// ErrMoved refuses a held directory that its path no longer names.
var ErrMoved = errors.New("durable: the path no longer names the held directory")

// Dir is one opened directory. Every name is reached through it, never through
// its path again. Every failure is returned as it is.
type Dir struct {
	directory *os.File
	path      string
}

// Hold opens the directory at path. A link or anything else in its place is
// refused, not followed.
func Hold(path string) (*Dir, error) {
	directory, err := os.OpenFile(path, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	return &Dir{directory, path}, nil
}

// Fd is the descriptor of the held directory, for a lock on it.
func (d *Dir) Fd() int {
	return int(d.directory.Fd())
}

// Named answers ErrMoved when the path no longer names the held directory: no
// reader would find what was written into it.
func (d *Dir) Named() error {
	var found unix.Stat_t
	held, err := descriptor.Stat(d.Fd())
	if err == nil {
		err = unix.Lstat(d.path, &found)
	}
	if err == nil && !descriptor.Same(held, found) {
		err = ErrMoved
	}
	return err
}

// Stat describes a name without following it.
func (d *Dir) Stat(name string) (unix.Stat_t, error) {
	var info unix.Stat_t
	err := unix.Fstatat(d.Fd(), name, &info, unix.AT_SYMLINK_NOFOLLOW)
	return info, err
}

// Open opens a name through no link. It does not block, so that a pipe in the
// file's place can be refused and is not waited for.
func (d *Dir) Open(name string, flags int, mode uint32) (*os.File, error) {
	fd, err := unix.Openat(d.Fd(), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, mode)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

// Create makes a new private file, as the function of that name does.
func (d *Dir) Create(name string) (*os.File, error) {
	return Create(d.Fd(), name)
}

// Rename gives a name of the directory another one, over what has it.
func (d *Dir) Rename(from, to string) error {
	return unix.Renameat(d.Fd(), from, d.Fd(), to)
}

// Remove removes a name that is no directory.
func (d *Dir) Remove(name string) error {
	return unix.Unlinkat(d.Fd(), name, 0)
}

// Sync makes the names in the directory durable.
func (d *Dir) Sync() error {
	return d.directory.Sync()
}

// Close gives the directory up, and every lock on it.
func (d *Dir) Close() error {
	return d.directory.Close()
}
