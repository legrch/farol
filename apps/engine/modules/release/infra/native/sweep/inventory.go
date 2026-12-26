//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"path"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
	treenative "github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
)

const (
	// most is how many entries an image may have to be removed. The application has
	// less than a thousand.
	most = 10_000

	application = "Farol.app"
	finder      = ".DS_Store"
)

var (
	errContent  = errors.New("its content is not the recorded one")
	errBeside   = errors.New("something is beside the application")
	errMany     = errors.New("too many entries")
	errUnlisted = errors.New("it has something that its removal record does not list")
)

// inventory is every entry of an image, by its path in it.
type inventory map[string]item

// item is which entry it is: its kind, inode and birth. The number of the disk may
// be another one after a boot.
type item [3]string

func itemOf(mode uint32, is delivery.Identity) item {
	kind := "other"
	switch mode & unix.S_IFMT {
	case unix.S_IFDIR:
		kind = "folder"
	case unix.S_IFREG:
		kind = "file"
	case unix.S_IFLNK:
		kind = "link"
	}
	return item{kind, is.Inode, is.Birth}
}

// measure lists what the image has, if its content has the recorded digest. That of
// a capture is of the application in it, beside which the Finder may have left its
// file.
func (r *root) measure(ctx context.Context, parent, held *level, image sweep.Image) (inventory, error) {
	list := inventory{}
	if image.Folder != sweep.Captures {
		return list, r.digest(ctx, parent, held, image.Digest, list)
	}
	names, err := held.folder.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	var app delivery.Identity
	for _, name := range names {
		is, mode, err := r.add(list, held.fd(), name)
		switch {
		case err != nil:
			return nil, err
		case name == application:
			app = is
		case name != finder || mode&unix.S_IFMT != unix.S_IFREG:
			return nil, errBeside
		}
	}
	return list, r.down(held, application, application, app, func(at *level) error { return r.digest(ctx, held, at, image.Digest, list) })
}

// digest lists the entries of an application while its content is measured.
func (r *root) digest(ctx context.Context, parent, app *level, want string, list inventory) error {
	err := treenative.Held(ctx, parent.folder, app.folder, app.name, want, func(folder int, at string, inode uint64) error {
		is, _, err := r.add(list, folder, app.below(at))
		if err == nil && is.Inode != strconv.FormatUint(inode, 10) {
			err = errChanged
		}
		return err
	})
	var refusal *treenative.Error
	if errors.As(err, &refusal) && ctx.Err() == nil {
		return errors.Join(errContent, err)
	}
	return err
}

// add lists the entry that has the last name of the path in the opened folder.
func (r *root) add(list inventory, folder int, at string) (delivery.Identity, uint32, error) {
	name := path.Base(at)
	is, mode, _, err := r.system.entry(folder, name)
	if err == nil {
		err = r.local(is)
	}
	if err == nil && len(list) == most {
		err = errMany
	}
	if err != nil {
		return is, mode, err
	}
	if mode&unix.S_IFMT == unix.S_IFDIR {
		// Only opening it tells whether something is mounted on it.
		opened, now, err := r.enter(folder, name)
		if err != nil {
			return is, mode, err
		}
		if err := opened.Close(); err != nil || now != is {
			return is, mode, errors.Join(errChanged, err)
		}
	}
	list[at] = itemOf(mode, is)
	return is, mode, nil
}
