//go:build darwin || linux

package sweep

import (
	"context"
	"errors"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
	"github.com/legrch/farol/pkg/trace"
)

var (
	errUnproven  = errors.New("its content was not measured")
	errDisplaced = errors.New("something else took its place and is kept under the retired name")
)

// Prove reads all of the image and changes nothing. What is left of a retired one was
// measured before, so it only has to be on the list of its record.
func (r *root) Prove(ctx context.Context, image sweep.Image) error {
	return r.within(image, func(parent, held *level) error {
		if image.Retired != "" {
			found, err := r.recorded(image)
			if err != nil {
				return err
			}
			return r.walk(ctx, held, found.Entries, func(*level, string, delivery.Identity, int) error { return nil })
		}
		list, err := r.measure(ctx, parent, held, image)
		if err != nil {
			return err
		}
		r.proven[image.Is] = list
		return nil
	})
}

// recorded is the record of a retired image as it was written or read.
func (r *root) recorded(image sweep.Image) (record, error) {
	found, ok := r.records[image.Retired]
	if !ok || !found.names(image, r.device) {
		return record{}, errIntent
	}
	return found, nil
}

// Retire writes the record and renames the image. Another object that took the
// name in between gets it back; if it cannot, it stays where it is, and the record,
// which does not name it, allows nothing.
func (r *root) Retire(image sweep.Image) (sweep.Image, error) {
	entries, ok := r.proven[image.Is]
	if !ok {
		return image, errUnproven
	}
	retired := image
	retired.Retired = retiredName()
	err := r.within(image, func(parent, _ *level) error {
		written, err := r.write(parent, retired, entries)
		if err != nil {
			return err
		}
		trace.Step("rename image")
		if err := r.change(parent, image.Name, image.Is, func(dir int) error {
			return r.system.move(dir, image.Name, retired.Retired)
		}); err != nil {
			return errors.Join(err, r.drop(parent, written))
		}
		if is, err := r.own(parent.folder, retired.Retired, others); err != nil || is != image.Is {
			if back := r.change(parent, retired.Retired, is, func(dir int) error {
				return r.system.move(dir, retired.Retired, image.Name)
			}); back != nil {
				return errors.Join(errDisplaced, err, back)
			}
			return errors.Join(errChanged, err, r.drop(parent, written))
		}
		r.records[retired.Retired] = written
		return r.system.sync(parent.folder)
	})
	return retired, err
}

// Restore gives the image its name back while nothing else has it.
func (r *root) Restore(image sweep.Image) error {
	found, err := r.recorded(image)
	if err != nil {
		return err
	}
	return r.within(image, func(parent, _ *level) error {
		if err := r.change(parent, image.Retired, image.Is, func(dir int) error {
			return r.system.move(dir, image.Retired, image.Name)
		}); err != nil {
			return err
		}
		if err := r.system.sync(parent.folder); err != nil {
			return err
		}
		return r.drop(parent, found)
	})
}

// Remove empties the image through its own descriptor, so what takes its name
// meanwhile keeps its content, and takes only what the record lists.
func (r *root) Remove(ctx context.Context, image sweep.Image) error {
	found, err := r.recorded(image)
	if err != nil {
		return err
	}
	return r.within(image, func(parent, held *level) error {
		if err := r.same(parent, found); err != nil {
			return err
		}
		unlink := func(at *level, name string, is delivery.Identity, flags int) error {
			return r.change(at, name, is, func(dir int) error { return r.system.unlink(dir, name, flags) })
		}
		trace.Step("rm image")
		if err := r.walk(ctx, held, found.Entries, unlink); err != nil {
			return err
		}
		if err := unlink(parent, image.Retired, image.Is, unix.AT_REMOVEDIR); err != nil {
			return err
		}
		if err := r.system.sync(parent.folder); err != nil {
			return err
		}
		return r.drop(parent, found)
	})
}
