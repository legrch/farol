// Package fence is the execution fence's files under one launch root, in the
// names, bytes, modes and lock protocol of the TypeScript fence that shares
// them: apps of both versions read each other's state.
//
// The directory is opened without following links and entries are reached
// through that descriptor. The files are never removed by a failure path other
// than the temporary record whose rename failed.
package fence

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/pkg/descriptor"
)

// Repo holds only paths: nothing is touched until a method asks.
type Repo struct {
	root      string
	directory string
	mutation  string
	sync      func(int) error
	close     func(int) error
}

var _ repoport.Fence = (*Repo)(nil)

// New takes the launch root.
func New(root string) (*Repo, error) {
	if !filepath.IsAbs(root) || strings.ContainsRune(root, 0) {
		return nil, domain.ErrFenceRoot
	}
	root = filepath.Clean(root)
	return &Repo{
		root:      root,
		directory: filepath.Join(root, fence.Directory),
		mutation:  filepath.Join(root, fence.Mutation),
		sync:      unix.Fsync,
		close:     unix.Close,
	}, nil
}

// open answers a descriptor of the fence directory.
func (r *Repo) open() (int, error) {
	return unix.Open(r.directory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
}

// in runs one step on the directory's descriptor.
func (r *Repo) in(step func(dir int) error) error {
	dir, err := r.open()
	if err != nil {
		return err
	}
	return errors.Join(step(dir), r.close(dir))
}

// change runs one step that writes. Once the step answers that the directory
// was changed, no later failure, its closing included, can answer that nothing
// happened.
func (r *Repo) change(step func(dir int) (bool, error)) error {
	changed := false
	err := r.in(func(dir int) (err error) {
		changed, err = step(dir)
		return err
	})
	if changed {
		return fence.Doubtful(err)
	}
	return err
}

func (r *Repo) ListEntries() (*repoport.ListEntriesResult, error) {
	dir, err := r.open()
	if errors.Is(err, unix.ENOENT) {
		return &repoport.ListEntriesResult{
			Names:   nil,
			Present: false,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(dir), r.directory)
	names, err := file.Readdirnames(-1)
	if err = errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	slices.Sort(names)
	return &repoport.ListEntriesResult{
		Names:   names,
		Present: true,
	}, nil
}

func (r *Repo) RemoveEntry(name string) (bool, error) {
	removed := false
	err := r.change(func(dir int) (bool, error) {
		err := unix.Unlinkat(dir, name, 0)
		removed = err == nil
		return removed, err
	})
	if !removed && errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return removed, err
}

func (r *Repo) CheckEntry(name string) error {
	return r.in(func(dir int) error {
		var info unix.Stat_t
		if err := unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if !descriptor.Plain(info) {
			return domain.ErrFenceLock
		}
		return nil
	})
}

func (r *Repo) HasEntry(name string) (bool, error) {
	err := r.in(func(dir int) error {
		var info unix.Stat_t
		return unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (r *Repo) RenameEntry(p repoport.RenameEntryParams) error {
	return r.change(func(dir int) (bool, error) {
		err := unix.Renameat(dir, p.From, dir, p.To)
		return err == nil, fence.Doubtful(err)
	})
}

func (r *Repo) SyncEntries() error {
	return r.in(func(dir int) error { return r.sync(dir) })
}

// stat is the metadata of one name in an open directory.
func stat(dir int, name string) (info unix.Stat_t, err error) {
	err = unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW)
	return info, err
}

// regular reports whether an open descriptor is one private plain file.
func regular(fd int) bool {
	info, err := descriptor.Stat(fd)
	return err == nil && descriptor.Plain(info)
}
