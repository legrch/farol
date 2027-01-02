//go:build darwin || linux

package conversation

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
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
	chmod    func(descriptor int, mode uint32) error
	// moveAside renames an entry within one directory, never over another.
	moveAside func(directory int, from, to string) error
}

// File.Sync is used for the record and for its directory: on darwin it flushes
// the drive cache, as the sync of the TypeScript store does.
func native() system {
	return system{
		openat:    unix.Openat,
		renameat:  unix.Renameat,
		unlinkat:  unix.Unlinkat,
		chmod:     unix.Fchmod,
		moveAside: descriptor.RenameNew,
		write:     (*os.File).Write,
		sync:      (*os.File).Sync,
		close:     (*os.File).Close,
	}
}

// directory is the opened record directory of one call. Every entry is reached
// through it, never through the path again.
type directory struct {
	state    string
	file     *os.File
	identity unix.Stat_t
}

func (d directory) descriptor() int {
	return int(d.file.Fd())
}

// current reports whether the path still names the opened directory.
func (d directory) current() bool {
	fd, err := walk(d.state)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	named, err := descriptor.Stat(fd)
	return err == nil && descriptor.Same(named, d.identity)
}

// walk opens the record directory from the state directory. The state directory
// is followed as it is named; the step below it follows no link.
func walk(state string) (int, error) {
	trusted, err := unix.Open(state, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	defer unix.Close(trusted)
	return unix.Openat(trusted, folder, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
}

// errUnsynced is a record directory whose name in the state directory is not
// proven durable.
var errUnsynced = errors.New("the saved conversation directory is not synced")

// create makes the state directory and the record directory below it.
func (r *Repo) create() error {
	err := durable.Make(r.state)
	if errors.Is(err, durable.ErrUnsynced) {
		return errors.Join(errUnsynced, err)
	}
	if err != nil {
		return err
	}
	trusted, err := unix.Open(r.state, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(trusted)
	err = unix.Mkdirat(trusted, folder, 0o700)
	if errors.Is(err, unix.EEXIST) {
		return nil
	}
	if err == nil {
		r.proven.Store(false)
	}
	return err
}

// changing is directory for a call that answers for what it wrote. The name of
// the record directory is synced into the state directory first. That is done
// once in a process, because an earlier one may have ended before it.
func (r *Repo) changing() (directory, error) {
	records, err := r.directory()
	if err != nil || r.proven.Load() {
		return records, err
	}
	trusted, err := os.Open(r.state)
	if err == nil {
		err = errors.Join(r.system.sync(trusted), trusted.Close())
	}
	if err != nil {
		return directory{}, errors.Join(errUnsynced, err, records.file.Close())
	}
	r.proven.Store(true)
	return records, nil
}

// unopened is the answer of a change whose record directory was not opened.
func unopened(err error) repoport.SavedConversationWrite {
	if errors.Is(err, errUnsynced) {
		return repoport.SavedConversationUnproven
	}
	return repoport.SavedConversationRefused
}

// directory creates and opens the record directory. It must be a directory of
// this user and no link; access by others is taken away. Both are decided on the
// opened descriptor, which is also the only thing changed.
func (r *Repo) directory() (directory, error) {
	if err := r.create(); err != nil {
		return directory{}, err
	}
	fd, err := walk(r.state)
	// A link or a file in its place: systems differ in which of the two they say.
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
		return directory{}, repoport.ErrSavedConversationUnsafe
	}
	if err != nil {
		return directory{}, err
	}
	opened := directory{
		state: r.state,
		file:  os.NewFile(uintptr(fd), folder),
	}
	opened.identity, err = descriptor.Stat(fd)
	if err == nil && int(opened.identity.Uid) != r.user {
		err = repoport.ErrSavedConversationUnsafe
	}
	if err == nil && uint32(opened.identity.Mode)&0o077 != 0 {
		err = r.system.chmod(fd, 0o700)
	}
	if err != nil {
		return directory{}, errors.Join(err, opened.file.Close())
	}
	return opened, nil
}

// private reports whether an entry is a record file only its owner can reach.
func (r *Repo) private(entry unix.Stat_t) bool {
	return uint32(entry.Mode)&unix.S_IFMT == unix.S_IFREG && entry.Nlink == 1 &&
		int(entry.Uid) == r.user && uint32(entry.Mode)&0o077 == 0
}
