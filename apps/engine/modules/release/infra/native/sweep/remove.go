//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
	"github.com/legrch/farol/pkg/trace"
)

var errDisplaced = errors.New("something else took its place and is kept under the retired name")

// Whole looks through all of the image and changes nothing.
func (r *root) Whole(ctx context.Context, image sweep.Image) error {
	return r.within(image, func(_ *os.File, held *level) error {
		return r.walk(ctx, held, func(*level, string, int) error { return nil })
	})
}

// within holds the folder of the image and the image itself.
func (r *root) within(image sweep.Image, do func(folder *os.File, held *level) error) error {
	folder, err := r.parent(image)
	if err != nil {
		return err
	}
	// What a folder was opened for is over by then.
	defer func() { _ = folder.Close() }()
	held, err := r.open(folder, image)
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	return do(folder, &level{folder: held, name: image.Now(), is: image.Is, in: &level{folder: folder}})
}

// Retire writes the record and renames the image. Another object that took the
// name in between gets it back; if it cannot, it stays where it is, and the record,
// which does not name it, allows nothing.
func (r *root) Retire(image sweep.Image) (sweep.Image, error) {
	retired := image
	retired.Retired = retiredName()
	err := r.within(image, func(folder *os.File, _ *level) error {
		at := int(folder.Fd())
		if err := r.write(folder, retired); err != nil {
			return err
		}
		trace.Step("rename image")
		if err := r.system.move(at, image.Name, retired.Retired); err != nil {
			return errors.Join(err, r.drop(folder, retired.Retired))
		}
		if is, err := r.own(folder, retired.Retired, others); err != nil || is != image.Is {
			if back := r.system.move(at, retired.Retired, image.Name); back != nil {
				return errors.Join(errDisplaced, err, back)
			}
			return errors.Join(errChanged, err, r.drop(folder, retired.Retired))
		}
		return r.system.sync(folder)
	})
	return retired, err
}

// Restore gives the image its name back while nothing else has it.
func (r *root) Restore(image sweep.Image) error {
	return r.within(image, func(folder *os.File, _ *level) error {
		if err := r.system.move(int(folder.Fd()), image.Retired, image.Name); err != nil {
			return err
		}
		if err := r.system.sync(folder); err != nil {
			return err
		}
		return r.drop(folder, image.Retired)
	})
}

// Remove empties the image through its own descriptor, so what takes its name
// meanwhile keeps its content.
func (r *root) Remove(ctx context.Context, image sweep.Image) error {
	return r.within(image, func(folder *os.File, held *level) error {
		record, err := r.read(folder, image.Retired)
		if err != nil {
			return err
		}
		if !record.names(image, r.device) {
			return errIntent
		}
		// What a removal that was cut short left has nothing new beside it.
		if err := r.top(folder, image); err != nil {
			return err
		}
		trace.Step("rm image")
		if err := r.walk(ctx, held, func(at *level, name string, flags int) error {
			if err := r.placed(at); err != nil {
				return err
			}
			return r.system.unlink(int(at.folder.Fd()), name, flags)
		}); err != nil {
			return err
		}
		if is, err := r.own(folder, image.Retired, others); err != nil || is != image.Is {
			return errors.Join(errChanged, err)
		}
		if err := r.system.unlink(int(folder.Fd()), image.Retired, unix.AT_REMOVEDIR); err != nil {
			return err
		}
		if err := r.system.sync(folder); err != nil {
			return err
		}
		return r.drop(folder, image.Retired)
	})
}
