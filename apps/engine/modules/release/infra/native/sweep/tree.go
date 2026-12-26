//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// walk visits all that is below an opened folder, a folder after what is in it.
// Each folder is held while it is read, and everything has to be on the disk of the
// folder of updates. flags are those that unlink the entry.
func (r *root) walk(ctx context.Context, in *os.File, visit func(in *os.File, name string, flags int) error) error {
	names, err := in.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		is, mode, _, err := r.system.entry(int(in.Fd()), name)
		if err != nil {
			return err
		}
		if is.Device != r.is.Device {
			return errVolume
		}
		flags := 0
		if mode&unix.S_IFMT == unix.S_IFDIR {
			folder, opened, err := r.enter(in, name)
			if err != nil {
				return err
			}
			if opened == is {
				err = r.walk(ctx, folder, visit)
			} else {
				err = errChanged
			}
			if err := errors.Join(err, folder.Close()); err != nil {
				return err
			}
			flags = unix.AT_REMOVEDIR
		}
		if err := visit(in, name, flags); err != nil {
			return err
		}
	}
	return nil
}
