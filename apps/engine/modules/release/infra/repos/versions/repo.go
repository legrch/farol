// Package versions removes the versions of Farol that its profile folder keeps
// in installed-updates. It opens, lists and changes nothing else there and
// follows no link.
package versions

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/release/domain"
)

// folder is the only name of the profile that the repo touches.
const folder = "installed-updates"

// levels is how many levels of folders below folder are emptied entry by entry.
// A folder there holds one entry for each version, so a stop waits for one
// version at most.
const levels = 1

// owner is the permission a folder needs before its entries can be removed.
const owner fs.FileMode = 0o700

// Repo is the old versions of one profile folder.
type Repo struct {
	profile string
}

// New returns the old versions of the profile folder.
func New(profile string) *Repo {
	return &Repo{profile: profile}
}

// RemoveOld removes installed-updates, entry by entry and the folder last. It is
// done where the folder is absent, and refuses a link, a file and a folder of
// another account. It ends with the error of ctx between two entries; a later
// call goes on with what is left. An entry that cannot be removed does not keep
// the others.
func (r *Repo) RemoveOld(ctx context.Context) (result error) {
	profile, err := os.OpenRoot(r.profile)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, profile.Close()) }()
	found, err := profile.Lstat(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !found.IsDir() {
		return domain.ErrNotFolder
	}
	stat, known := found.Sys().(*syscall.Stat_t)
	if !known || int(stat.Uid) != os.Geteuid() {
		return domain.ErrNotOwned
	}
	old, err := enter(profile, folder)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, old.Close()) }()
	if err := empty(ctx, old, levels); err != nil {
		return err
	}
	return profile.Remove(folder)
}

// empty removes every entry of directory. A folder among them is emptied the
// same way while deeper is above zero.
func empty(ctx context.Context, directory *os.Root, deeper int) error {
	entries, err := list(directory)
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if err := remove(ctx, directory, entry, deeper); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func remove(ctx context.Context, directory *os.Root, entry fs.DirEntry, deeper int) (result error) {
	// A link is not a folder here: it is removed itself.
	if entry.IsDir() {
		child, err := enter(directory, entry.Name())
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, child.Close()) }()
		if deeper > 0 {
			err = empty(ctx, child, deeper-1)
		} else {
			err = unlock(child)
		}
		if err != nil {
			return err
		}
	}
	return directory.RemoveAll(entry.Name())
}

// unlock lets the owner write in every folder below directory.
func unlock(directory *os.Root) error {
	entries, err := list(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		child, err := enter(directory, entry.Name())
		if err != nil {
			return err
		}
		if err := errors.Join(unlock(child), child.Close()); err != nil {
			return err
		}
	}
	return nil
}

// enter opens the folder name of parent, and only that folder: what a link
// leads to is refused. The owner gets what removing its entries needs.
func enter(parent *os.Root, name string) (*os.Root, error) {
	found, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !found.IsDir() {
		return nil, domain.ErrNotFolder
	}
	if mode := found.Mode().Perm(); mode&owner != owner {
		if err := parent.Chmod(name, mode|owner); err != nil {
			return nil, err
		}
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err == nil && !os.SameFile(found, opened) {
		err = domain.ErrMoved
	}
	if err != nil {
		return nil, errors.Join(err, child.Close())
	}
	return child, nil
}

func list(directory *os.Root) (entries []fs.DirEntry, result error) {
	opened, err := directory.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, opened.Close()) }()
	return opened.ReadDir(-1)
}
