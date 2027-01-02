//go:build darwin || linux

package registry

import (
	"errors"
	"io/fs"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/limit"
)

// directoryHandle gives the held directory the errors of this store.
type directoryHandle struct {
	held *durable.Dir
}

// openFolder makes the directory if it is absent, refuses one that is not the
// owner's own directory and takes back the access of others.
func openFolder(path string) (folder, error) {
	err := durable.Private(path)
	if errors.Is(err, durable.ErrForeign) {
		return nil, repoport.ErrRegistryUnsafe
	}
	if err != nil {
		return nil, unreadable(err)
	}
	held, err := durable.Hold(path)
	if err != nil {
		return nil, unreadable(err)
	}
	return directoryHandle{held}, nil
}

func unreadable(cause error) error {
	return errors.Join(repoport.ErrRegistryUnreadable, cause)
}

// lock is a kernel lock on the open directory itself. Closing it, or the end of
// the process, gives it up; a child process does not inherit the descriptor.
func (d directoryHandle) lock() (bool, error) {
	err := unix.Flock(d.held.Fd(), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return true, nil
	}
	if err != nil {
		return false, unreadable(err)
	}
	return false, nil
}

// named refuses a directory that its path no longer names: nobody would find
// what was written into it, and its lock would exclude nobody.
func (d directoryHandle) named() error {
	err := d.held.Named()
	if errors.Is(err, durable.ErrMoved) {
		return repoport.ErrRegistryUnsafe
	}
	if err != nil {
		return unreadable(err)
	}
	return nil
}

func (d directoryHandle) stat(name string) (entry, error) {
	info, err := d.held.Stat(name)
	if errors.Is(err, unix.ENOENT) {
		return entry{}, fs.ErrNotExist
	}
	if err != nil {
		return entry{}, unreadable(err)
	}
	return describe(info), nil
}

func describe(info unix.Stat_t) entry {
	return entry{
		device:   uint64(info.Dev),
		inode:    uint64(info.Ino),
		size:     info.Size,
		modified: info.Mtim.Nano(),
		private:  descriptor.Plain(info),
	}
}

// read judges the opened file, never the name it was opened by.
func (d directoryHandle) read(name string) ([]byte, error) {
	opened, err := d.held.Open(name, unix.O_RDONLY, 0)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, fs.ErrNotExist
	case errors.Is(err, unix.ELOOP):
		return nil, repoport.ErrRegistryUnsafe
	case err != nil:
		return nil, unreadable(err)
	}
	defer opened.Close()
	info, err := descriptor.Stat(int(opened.Fd()))
	if err != nil {
		return nil, unreadable(err)
	}
	if !describe(info).private {
		return nil, repoport.ErrRegistryUnsafe
	}
	data, err := limit.Read(opened, maxBytes)
	if errors.Is(err, limit.ErrTooLarge) {
		return nil, repoport.ErrRegistryCorrupt
	}
	if err != nil {
		return nil, unreadable(err)
	}
	return data, nil
}

func (d directoryHandle) create(name string) (file, error) {
	// The mask of the process must not decide the mode of the stored file.
	created, err := d.held.Create(name)
	if err != nil {
		return nil, err
	}
	return created, nil
}

func (d directoryHandle) rename(from, to string) error {
	return d.held.Rename(from, to)
}

func (d directoryHandle) remove(name string) error {
	return d.held.Remove(name)
}

func (d directoryHandle) sync() error {
	return d.held.Sync()
}

func (d directoryHandle) close() error {
	return d.held.Close()
}
