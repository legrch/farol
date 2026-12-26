//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// level is a held folder and where it was found, up to the folder of the image,
// which is only held.
type level struct {
	folder *os.File
	name   string
	is     delivery.Identity
	in     *level
}

// placed is nil while each folder up to the image still has its name: a held folder
// can be moved anywhere, and what is in it goes along.
func (r *root) placed(at *level) error {
	for ; at.in != nil; at = at.in {
		if is, _, _, err := r.system.entry(int(at.in.folder.Fd()), at.name); err != nil || is != at.is {
			return errors.Join(errChanged, err)
		}
	}
	return nil
}

// visit does one thing to an entry; flags are those that unlink it.
type visit func(at *level, name string, flags int) error

// walk visits all that is below a held folder, a folder after what is in it, and
// everything has to be on the disk of the folder of updates. What fails is left with
// the folders above it. The rest is still visited, unless the tree is not the one
// that was looked at or the caller gave up.
func (r *root) walk(ctx context.Context, at *level, do visit) error {
	names, err := at.folder.Readdirnames(-1)
	if err != nil {
		return err
	}
	var failed []error
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failed, err)...)
		}
		err := r.step(ctx, at, name, do)
		if err != nil {
			failed = append(failed, err)
		}
		if errors.Is(err, errVolume) || errors.Is(err, errChanged) {
			break
		}
	}
	return errors.Join(failed...)
}

func (r *root) step(ctx context.Context, at *level, name string, do visit) error {
	is, mode, _, err := r.system.entry(int(at.folder.Fd()), name)
	if err != nil {
		return err
	}
	if is.Device != r.is.Device {
		return errVolume
	}
	flags := 0
	if mode&unix.S_IFMT == unix.S_IFDIR {
		folder, opened, err := r.enter(at.folder, name)
		if err != nil {
			return err
		}
		if opened == is {
			err = r.walk(ctx, &level{folder: folder, name: name, is: is, in: at}, do)
		} else {
			err = errChanged
		}
		if err := errors.Join(err, folder.Close()); err != nil {
			return err
		}
		flags = unix.AT_REMOVEDIR
	}
	return do(at, name, flags)
}
