//go:build darwin || linux

package admission

import (
	"errors"
	"os"

	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

var (
	errUntrusted = errors.New("admission: the record directory is not a private directory of this user")
	// errMissing means that the first lookup found no record directory. A
	// directory that disappears later is a failure like any other.
	errMissing = errors.New("admission: there is no record directory")
)

// system holds the calls whose failure changes an answer. Only tests replace
// one, to fail or to die exactly there.
type system struct {
	open     func(path string, flags int, mode uint32) (int, error)
	openat   func(directory int, name string, flags int, mode uint32) (int, error)
	write    func(*os.File, []byte) (int, error)
	sync     func(*os.File) error
	close    func(*os.File) error
	unlinkat func(directory int, name string, flags int) error
	fstatat  func(directory int, name string, stat *unix.Stat_t, flags int) error
	flock    func(descriptor int, how int) error
}

// File.Sync is used for the records and for their directory: on darwin it
// flushes the drive cache, as the fsync of the TypeScript provider does.
func native() system {
	return system{
		open: unix.Open, openat: unix.Openat, unlinkat: unix.Unlinkat,
		fstatat: unix.Fstatat, flock: unix.Flock,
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

// presence is what a lookup proves about one entry.
type presence int

const (
	// uncertain: the lookup failed, so it proves neither of the other two.
	uncertain presence = iota
	existent
	absent
)

func (r *Repository) lookup(records directory, name string) presence {
	var entry unix.Stat_t
	switch err := r.system.fstatat(records.descriptor(), name, &entry, unix.AT_SYMLINK_NOFOLLOW); {
	case err == nil:
		return existent
	case errors.Is(err, unix.ENOENT):
		return absent
	default:
		return uncertain
	}
}

// directory opens the record directory, which must be a directory of this user
// and no symbolic link; another mode than 0700 is repaired.
func (r *Repository) directory() (directory, error) {
	var listed unix.Stat_t
	switch err := unix.Lstat(r.root, &listed); {
	case errors.Is(err, unix.ENOENT):
		return directory{}, errMissing
	case err != nil:
		return directory{}, err
	}
	if uint32(listed.Mode)&unix.S_IFMT != unix.S_IFDIR || int(listed.Uid) != r.user {
		return directory{}, errUntrusted
	}
	if uint32(listed.Mode)&0o777 != 0o700 {
		if err := os.Chmod(r.root, 0o700); err != nil {
			return directory{}, err
		}
	}
	fd, err := r.system.open(r.root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return directory{}, err
	}
	opened := directory{path: r.root, file: os.NewFile(uintptr(fd), r.root)}
	opened.identity, err = descriptor.Stat(fd)
	if err != nil || !descriptor.Same(opened.identity, listed) {
		return directory{}, errors.Join(errUntrusted, err, opened.file.Close())
	}
	return opened, nil
}
