// Package versions removes the versions of Farol that its profile folder keeps
// in installed-updates.
//
// Its authority is that folder: whatever lies in installed-updates is removed,
// and nothing outside it is changed even when names are replaced meanwhile. The
// profile folder is the only thing outside installed-updates that is opened, and
// nothing else in it is listed. Everything below it is reached by a name in an
// open folder, never by a path, and no link is followed.
//
// A folder can be moved or replaced while it is being emptied. So the names from
// installed-updates down to that folder are compared with the open folders
// before each listing and each change, and any difference ends the removal. A
// move between that comparison and the one call after it is not seen before the
// call, so at most one entry of a folder that was moved out is changed.
package versions

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/legrch/farol/apps/engine/modules/release/domain"
	"golang.org/x/sys/unix"
)

// folder is the only name of the profile that the repo touches.
const folder = "installed-updates"

// owner is the permission a folder needs before its entries can be removed.
const owner = 0o700

// errBroken ends the whole removal, where another failure keeps its entry only.
var errBroken = fmt.Errorf("%w while it was being emptied", domain.ErrMoved)

// link is an open folder of the chain from installed-updates down to the one
// being emptied.
type link struct {
	above  *link
	parent int
	name   string
	fd     int
	found  unix.Stat_t
}

// held refuses where a name of the chain no longer holds the folder that was
// opened by it.
func (l *link) held() error {
	for ; l != nil; l = l.above {
		found, err := look(l.parent, l.name)
		if err != nil {
			return errors.Join(errBroken, err)
		}
		if found.Dev != l.found.Dev || found.Ino != l.found.Ino || !isFolder(found) {
			return errBroken
		}
	}
	return nil
}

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
// entry that cannot be removed does not keep the others; a folder that was moved
// while it was being emptied ends the removal with domain.ErrMoved.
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
	return removeFolder(ctx, nil, at, folder, found, uint64(own.Dev))
}

// remove removes the entry name of the folder in. device is the one of the
// profile folder. An entry that is gone is done.
func remove(ctx context.Context, in *link, name string, device uint64) error {
	found, err := look(in.fd, name)
	if err == nil {
		if isFolder(found) {
			return removeFolder(ctx, in, in.fd, name, found, device)
		}
		if err := in.held(); err != nil {
			return err
		}
		// A link is not a folder here: it is removed itself.
		err = retry(func() error { return unix.Unlinkat(in.fd, name, 0) })
	}
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

// removeFolder empties and removes the folder name of parent that the first look
// found. above is the chain down to parent, nil where parent is the profile
// folder. Only the very folder of that look is changed.
func removeFolder(ctx context.Context, above *link, parent int, name string, found unix.Stat_t, device uint64) (result error) {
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
	chain := &link{
		above:  above,
		parent: parent,
		name:   name,
		fd:     fd,
		found:  opened,
	}
	if mode := uint32(opened.Mode) & 0o7777; mode&owner != owner {
		if err := chain.held(); err != nil {
			return err
		}
		if err := retry(func() error { return unix.Fchmod(fd, mode|owner) }); err != nil {
			return err
		}
	}
	if err := empty(ctx, chain, directory, device); err != nil {
		return err
	}
	if err := chain.held(); err != nil {
		return err
	}
	err = retry(func() error { return unix.Unlinkat(parent, name, unix.AT_REMOVEDIR) })
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}

// empty removes every entry of directory, the last folder of chain.
func empty(ctx context.Context, chain *link, directory *os.File, device uint64) error {
	if err := chain.held(); err != nil {
		return err
	}
	names, err := directory.Readdirnames(-1)
	if err != nil {
		return err
	}
	var failures []error
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if err := remove(ctx, chain, name, device); err != nil {
			failures = append(failures, err)
			if errors.Is(err, errBroken) {
				break
			}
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
