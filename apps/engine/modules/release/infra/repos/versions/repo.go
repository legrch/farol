// Package versions removes the versions of Farol that its profile folder keeps
// in installed-updates.
//
// Its authority is that folder: whatever lies in installed-updates is removed,
// and nothing outside it is changed even when names are replaced meanwhile. The
// profile folder is the only thing outside installed-updates that is opened, and
// nothing else in it is listed. Everything below it is reached by a name in an
// open folder, never by a path, and no link is followed. Only a folder that is
// moved out of it while it is being emptied is still emptied.
package versions

import (
	"context"
	"errors"
	"os"

	"github.com/legrch/farol/apps/engine/modules/release/domain"
	"golang.org/x/sys/unix"
)

// folder is the only name of the profile that the repo touches.
const folder = "installed-updates"

// owner is the permission a folder needs before its entries can be removed.
const owner = 0o700

// Source opens a directory of the qualified profile. The caller closes it.
type Source interface {
	Open(path string) (*os.File, error)
}

// Repo is the old versions of one profile folder.
type Repo struct {
	source  Source
	profile string
}

// New returns the old versions of the profile folder, which source opens.
func New(source Source, profile string) *Repo {
	return &Repo{
		source:  source,
		profile: profile,
	}
}

// RemoveOld removes installed-updates, entry by entry and the folder last. It is
// done where the folder is absent. It refuses a link and a file of that name,
// and leaves a folder of another account or on another volume. It ends with the
// error of ctx between two entries; a later call goes on with what is left. An
// entry that cannot be removed does not keep the others.
func (r *Repo) RemoveOld(ctx context.Context) (result error) {
	profile, err := r.source.Open(r.profile)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, profile.Close()) }()
	at := int(profile.Fd())
	var own unix.Stat_t
	if err := retry(func() error { return unix.Fstat(at, &own) }); err != nil {
		return err
	}
	found, err := look(at, folder)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	if !isFolder(found) {
		return domain.ErrNotFolder
	}
	return removeFolder(ctx, at, folder, found, uint64(own.Dev))
}

// remove removes the entry name of the open folder parent. device is the one of
// the profile folder. An entry that is gone is done.
func remove(ctx context.Context, parent int, name string, device uint64) error {
	found, err := look(parent, name)
	if err == nil {
		if isFolder(found) {
			return removeFolder(ctx, parent, name, found, device)
		}
		// A link is not a folder here: it is removed itself.
		err = retry(func() error { return unix.Unlinkat(parent, name, 0) })
	}
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

// removeFolder empties and removes the folder name of parent that the first look
// found. Only the very folder of that look is changed.
func removeFolder(ctx context.Context, parent int, name string, found unix.Stat_t, device uint64) (result error) {
	if int(found.Uid) != os.Geteuid() {
		return domain.ErrNotOwned
	}
	if uint64(found.Dev) != device {
		return domain.ErrOtherVolume
	}
	var fd int
	err := retry(func() (err error) {
		fd, err = unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		return err
	})
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil
	// What is there now is a link or no folder.
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENOTDIR):
		return domain.ErrMoved
	case err != nil:
		return err
	}
	directory := os.NewFile(uintptr(fd), name)
	defer func() { result = errors.Join(result, directory.Close()) }()
	var opened unix.Stat_t
	if err := retry(func() error { return unix.Fstat(fd, &opened) }); err != nil {
		return err
	}
	if opened.Dev != found.Dev || opened.Ino != found.Ino || opened.Uid != found.Uid || !isFolder(opened) {
		return domain.ErrMoved
	}
	if mode := uint32(opened.Mode) & 0o7777; mode&owner != owner {
		if err := retry(func() error { return unix.Fchmod(fd, mode|owner) }); err != nil {
			return err
		}
	}
	if err := empty(ctx, directory, device); err != nil {
		return err
	}
	err = retry(func() error { return unix.Unlinkat(parent, name, unix.AT_REMOVEDIR) })
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

// empty removes every entry of the open folder directory.
func empty(ctx context.Context, directory *os.File, device uint64) error {
	names, err := directory.Readdirnames(-1)
	if err != nil {
		return err
	}
	var failures []error
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if err := remove(ctx, int(directory.Fd()), name, device); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// look is what the name holds in the open folder parent; a link is itself.
func look(parent int, name string) (found unix.Stat_t, err error) {
	err = retry(func() error { return unix.Fstatat(parent, name, &found, unix.AT_SYMLINK_NOFOLLOW) })
	return found, err
}

func isFolder(found unix.Stat_t) bool {
	return uint32(found.Mode)&unix.S_IFMT == unix.S_IFDIR
}

// retry repeats a call that a signal interrupted.
func retry(call func() error) error {
	for {
		if err := call(); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
