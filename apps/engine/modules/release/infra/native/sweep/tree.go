//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
)

// level is a held folder and where it was found. The first one is the folder of
// updates, by its own path.
type level struct {
	folder *os.File
	name   string
	is     delivery.Identity
	// path is where it is below the image.
	path string
	in   *level
}

func (l *level) fd() int { return int(l.folder.Fd()) }

func (l *level) below(name string) string {
	if l.path == "" {
		return name
	}
	return l.path + "/" + name
}

func (r *root) top() *level { return &level{folder: r.folder, name: r.path, is: r.is} }

// down holds a folder of a held one, the very one that is meant, while do runs.
func (r *root) down(at *level, name, path string, is delivery.Identity, do func(*level) error) error {
	folder, opened, err := r.enter(at.fd(), name)
	if err != nil {
		return err
	}
	// It was only read.
	defer func() { _ = folder.Close() }()
	if opened != is {
		return errChanged
	}
	return do(&level{folder: folder, name: name, is: is, path: path, in: at})
}

// parent holds the folder that has the image: the very one it was found in, while
// the folder of updates is still where the profile has it.
func (r *root) parent(image sweep.Image, do func(*level) error) error {
	top := r.top()
	if err := r.placed(top); err != nil {
		return err
	}
	return r.down(top, image.Folder, "", image.Parent, do)
}

// within holds the folder of the image and the image itself.
func (r *root) within(image sweep.Image, do func(parent, held *level) error) error {
	return r.parent(image, func(parent *level) error {
		if is, err := r.own(parent.folder, image.Now(), others); err != nil || is != image.Is {
			return errors.Join(errChanged, err)
		}
		return r.down(parent, image.Now(), "", image.Is, func(held *level) error { return do(parent, held) })
	})
}

// placed is nil while each folder up to that of updates is where it was found: a held
// folder can be moved anywhere, and what is in it goes along.
func (r *root) placed(at *level) error {
	for ; at != nil; at = at.in {
		in := unix.AT_FDCWD
		if at.in != nil {
			in = at.in.fd()
		}
		if is, _, _, err := r.system.entry(in, at.name); err != nil || is != at.is {
			return errors.Join(errChanged, err)
		}
	}
	return nil
}

// change does one thing to an entry while it is the very one that is meant and every
// folder above it is where it was found.
func (r *root) change(at *level, name string, is delivery.Identity, do func(dir int) error) error {
	if err := r.placed(at); err != nil {
		return err
	}
	if now, _, _, err := r.system.entry(at.fd(), name); err != nil || now != is {
		return errors.Join(errChanged, err)
	}
	return do(at.fd())
}

// visit does one thing to an entry; flags are those that unlink it.
type visit func(at *level, name string, is delivery.Identity, flags int) error

// walk visits all that is below a held folder, a folder after what is in it, and
// everything has to be on the list. What fails is left with the folders above it. The
// rest is still visited, unless the tree is not the listed one or the caller gave up.
func (r *root) walk(ctx context.Context, at *level, list inventory, do visit) error {
	names, err := at.folder.Readdirnames(-1)
	if err != nil {
		return err
	}
	var failed []error
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failed, err)...)
		}
		err := r.step(ctx, at, name, list, do)
		if err != nil {
			failed = append(failed, err)
		}
		if another(err) {
			break
		}
	}
	return errors.Join(failed...)
}

// another is whether the tree is not the listed one.
func another(err error) bool {
	return errors.Is(err, errVolume) || errors.Is(err, errBirth) || errors.Is(err, errChanged) || errors.Is(err, errUnlisted)
}

func (r *root) step(ctx context.Context, at *level, name string, list inventory, do visit) error {
	is, mode, _, err := r.system.entry(at.fd(), name)
	if err != nil {
		return err
	}
	if err := r.local(is); err != nil {
		return err
	}
	path := at.below(name)
	if listed, ok := list[path]; !ok || listed != itemOf(mode, is) {
		return errUnlisted
	}
	flags := 0
	if mode&unix.S_IFMT == unix.S_IFDIR {
		flags = unix.AT_REMOVEDIR
		if err := r.down(at, name, path, is, func(folder *level) error { return r.walk(ctx, folder, list, do) }); err != nil {
			return err
		}
	}
	return do(at, name, is, flags)
}
