//go:build darwin || linux

package operation

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/operation"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
)

// directoryHandle addresses every name through the one directory it opened.
type directoryHandle struct {
	directory *os.File
	path      string
}

// openFolder opens a directory of this user that is no symbolic link, as the
// access allows.
func openFolder(path string, how access) (folder, error) {
	var making error
	if how != listed {
		making = os.MkdirAll(path, 0o700)
	}
	var named unix.Stat_t
	if err := unix.Lstat(path, &named); err != nil {
		if how == listed && errors.Is(err, unix.ENOENT) {
			return nil, fs.ErrNotExist
		}
		return nil, unreadable(errors.Join(making, err))
	}
	if uint32(named.Mode)&unix.S_IFMT != unix.S_IFDIR || int(named.Uid) != os.Geteuid() {
		return nil, repo.ErrOperationUnsafe
	}
	if uint32(named.Mode)&0o077 != 0 {
		if how != repaired {
			return nil, repo.ErrOperationUnsafe
		}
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

func (d directoryHandle) descriptor() int { return int(d.directory.Fd()) }

// named refuses a directory that its path no longer names: no reader would find
// what was written into it.
func (d directoryHandle) named() error {
	var found unix.Stat_t
	held, err := descriptor.Stat(d.descriptor())
	if err == nil {
		err = unix.Lstat(d.path, &found)
	}
	if err != nil {
		return unreadable(err)
	}
	if !descriptor.Same(held, found) {
		return repo.ErrOperationUnsafe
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
		device: uint64(info.Dev), inode: uint64(info.Ino), mode: uint32(info.Mode), user: info.Uid, group: info.Gid,
		changed: info.Ctim.Nano(), size: info.Size,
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

// private opens a file for reading and judges what it opened, never the name.
func (d directoryHandle) private(name string) (*os.File, error) {
	opened, err := d.open(name, unix.O_RDONLY, 0)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, fs.ErrNotExist
	case errors.Is(err, unix.ELOOP):
		return nil, repo.ErrOperationUnsafe
	case err != nil:
		return nil, unreadable(err)
	}
	info, err := descriptor.Stat(int(opened.Fd()))
	switch {
	case err != nil:
		return nil, unreadable(errors.Join(err, opened.Close()))
	case !describe(info).private:
		return nil, errors.Join(repo.ErrOperationUnsafe, opened.Close())
	}
	return opened, nil
}

func (d directoryHandle) read(name string) ([]byte, error) {
	opened, err := d.private(name)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	data, err := limit.Read(opened, operation.RecordBytes)
	if errors.Is(err, limit.ErrTooLarge) {
		return nil, repo.ErrOperationCorrupt
	}
	if err != nil {
		return nil, unreadable(err)
	}
	return data, nil
}

func (d directoryHandle) flush(name string) error {
	opened, err := d.private(name)
	if err != nil {
		return err
	}
	return errors.Join(opened.Sync(), opened.Close())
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

func (d directoryHandle) names() ([]string, error) { return d.directory.Readdirnames(-1) }

func (d directoryHandle) sync() error { return d.directory.Sync() }

func (d directoryHandle) close() error { return d.directory.Close() }
