//go:build darwin || linux

package registry

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/pkg/limit"
)

// directoryHandle addresses every name through the one directory it opened.
type directoryHandle struct {
	directory *os.File
	path      string
}

// openFolder makes the directory if it is absent, refuses one that is not the
// owner's own directory and takes back the access of others.
func openFolder(path string) (folder, error) {
	made := os.MkdirAll(path, 0o700)
	var info unix.Stat_t
	if err := unix.Lstat(path, &info); err != nil {
		return nil, unreadable(errors.Join(made, err))
	}
	if uint32(info.Mode)&unix.S_IFMT != unix.S_IFDIR || int(info.Uid) != os.Geteuid() {
		return nil, repo.ErrRegistryUnsafe
	}
	if uint32(info.Mode)&0o077 != 0 {
		if err := unix.Chmod(path, 0o700); err != nil {
			return nil, unreadable(err)
		}
	}
	directory, err := os.OpenFile(path, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, unreadable(err)
	}
	return directoryHandle{directory, path}, nil
}

func unreadable(cause error) error { return errors.Join(repo.ErrRegistryUnreadable, cause) }

func (d directoryHandle) descriptor() int { return int(d.directory.Fd()) }

// lock is a kernel lock on the open directory itself. Closing it, or the end of
// the process, gives it up; a child process does not inherit the descriptor.
func (d directoryHandle) lock() (bool, error) {
	err := unix.Flock(d.descriptor(), unix.LOCK_EX|unix.LOCK_NB)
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
	var held, found unix.Stat_t
	if err := unix.Fstat(d.descriptor(), &held); err != nil {
		return unreadable(err)
	}
	if err := unix.Lstat(d.path, &found); err != nil {
		return unreadable(err)
	}
	if held.Dev != found.Dev || held.Ino != found.Ino {
		return repo.ErrRegistryUnsafe
	}
	return nil
}

func (d directoryHandle) stat(name string) (entry, error) {
	var info unix.Stat_t
	err := unix.Fstatat(d.descriptor(), name, &info, unix.AT_SYMLINK_NOFOLLOW)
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
		device: uint64(info.Dev), inode: uint64(info.Ino), size: info.Size, modified: info.Mtim.Nano(),
		private: uint32(info.Mode)&unix.S_IFMT == unix.S_IFREG && info.Nlink == 1 &&
			int(info.Uid) == os.Geteuid() && uint32(info.Mode)&0o077 == 0,
	}
}

// open does not block, so that a pipe in the file's place is refused and not
// waited for.
func (d directoryHandle) open(name string, flags int, mode uint32) (*os.File, error) {
	fd, err := unix.Openat(d.descriptor(), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, mode)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

// read judges the opened file, never the name it was opened by.
func (d directoryHandle) read(name string) ([]byte, error) {
	opened, err := d.open(name, unix.O_RDONLY, 0)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, fs.ErrNotExist
	case errors.Is(err, unix.ELOOP):
		return nil, repo.ErrRegistryUnsafe
	case err != nil:
		return nil, unreadable(err)
	}
	defer opened.Close()
	var info unix.Stat_t
	if err := unix.Fstat(int(opened.Fd()), &info); err != nil {
		return nil, unreadable(err)
	}
	if !describe(info).private {
		return nil, repo.ErrRegistryUnsafe
	}
	data, err := limit.Read(opened, maxBytes)
	if errors.Is(err, limit.ErrTooLarge) {
		return nil, repo.ErrRegistryCorrupt
	}
	if err != nil {
		return nil, unreadable(err)
	}
	return data, nil
}

func (d directoryHandle) create(name string) (file, error) {
	created, err := d.open(name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	// The mask of the process must not decide the mode of the stored file.
	if err := created.Chmod(0o600); err != nil {
		return nil, errors.Join(err, created.Close(), d.remove(name))
	}
	return created, nil
}

func (d directoryHandle) rename(from, to string) error {
	return unix.Renameat(d.descriptor(), from, d.descriptor(), to)
}

func (d directoryHandle) remove(name string) error { return unix.Unlinkat(d.descriptor(), name, 0) }

func (d directoryHandle) sync() error { return d.directory.Sync() }

func (d directoryHandle) close() error { return d.directory.Close() }
