//go:build darwin || linux

package conversation

import (
	"errors"
	"os"

	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// system holds the calls whose failure changes an answer. Only tests replace
// one, to fail exactly there.
type system struct {
	openat   func(directory int, name string, flags int, mode uint32) (int, error)
	write    func(*os.File, []byte) (int, error)
	sync     func(*os.File) error
	close    func(*os.File) error
	renameat func(from int, name string, to int, target string) error
	unlinkat func(directory int, name string, flags int) error
}

// File.Sync is used for the record and for its directory: on darwin it flushes
// the drive cache, as the sync of the TypeScript store does.
func native() system {
	return system{
		openat: unix.Openat, renameat: unix.Renameat, unlinkat: unix.Unlinkat,
		write: (*os.File).Write, sync: (*os.File).Sync, close: (*os.File).Close,
	}
}

// directory is the opened record directory of one call. Every entry is reached
// through it, never through the path again.
type directory struct {
	path     string
	file     *os.File
	identity unix.Stat_t
}

func (d directory) descriptor() int { return int(d.file.Fd()) }

// current reports whether the path still names the opened directory.
func (d directory) current() bool {
	var named unix.Stat_t
	return unix.Lstat(d.path, &named) == nil && descriptor.Same(named, d.identity)
}

// directory creates and opens the record directory. It must be a directory of
// this user and no link; access by others is taken away.
func (r *Repository) directory() (directory, error) {
	if err := os.MkdirAll(r.root, 0o700); err != nil {
		return directory{}, err
	}
	var listed unix.Stat_t
	if err := unix.Lstat(r.root, &listed); err != nil {
		return directory{}, err
	}
	if uint32(listed.Mode)&unix.S_IFMT != unix.S_IFDIR || int(listed.Uid) != r.user {
		return directory{}, repo.ErrSavedConversationUnsafe
	}
	if uint32(listed.Mode)&0o077 != 0 {
		if err := os.Chmod(r.root, 0o700); err != nil {
			return directory{}, err
		}
	}
	fd, err := unix.Open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return directory{}, err
	}
	opened := directory{path: r.root, file: os.NewFile(uintptr(fd), r.root)}
	opened.identity, err = descriptor.Stat(fd)
	if err != nil || !descriptor.Same(opened.identity, listed) {
		return directory{}, errors.Join(repo.ErrSavedConversationUnsafe, err, opened.file.Close())
	}
	return opened, nil
}

// private reports whether an entry is a record file only its owner can reach.
func (r *Repository) private(entry unix.Stat_t) bool {
	return uint32(entry.Mode)&unix.S_IFMT == unix.S_IFREG && entry.Nlink == 1 &&
		int(entry.Uid) == r.user && uint32(entry.Mode)&0o077 == 0
}
