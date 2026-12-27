//go:build darwin || linux

package preservation

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/modules/release/infra/native/tree"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// CopyImage copies an approved held application into an empty private parent.
// The caller retains both handles and the exclusion represented by current.
// The accept callback borrows the exact copied application before its
// handle is closed. Failed copies are retained for reconciliation.
func CopyImage(ctx context.Context, app, parent *os.File, digest string, current func(context.Context) error, accept func(*os.File) error) (err error) {
	if ctx == nil || ctx.Err() != nil || app == nil || parent == nil || current == nil || accept == nil || filepath.Base(app.Name()) != appName {
		return errInventory
	}
	pins := roots{}
	var appParent unix.Stat_t
	if unix.Lstat(filepath.Dir(app.Name()), &appParent) != nil {
		return errInventory
	}
	for _, f := range []*os.File{app, parent} {
		path := f.Name()
		if !filepath.IsAbs(path) || path == "/" || filepath.Clean(path) != path || len(path) > inventoryPathBytes {
			return errInventory
		}
		for dir := path; ; dir = filepath.Dir(dir) {
			var st unix.Stat_t
			if unix.Lstat(dir, &st) != nil || !permittedParent(path, dir, f == app, appParent, st) {
				return errInventory
			}
			if prior, ok := pins[dir]; ok && !sameDirectory(prior, st) {
				return errInventory
			}
			pins[dir] = st
			if dir == "/" {
				break
			}
		}
		st, e := descriptor.Stat(int(f.Fd()))
		if e != nil || !sameDirectory(st, pins[path]) || st.Uid != uint32(os.Geteuid()) {
			return errInventory
		}
		if f == app && st.Mode&07777 != 0755 || f == parent && st.Mode&07777 != 0700 {
			return errInventory
		}
	}
	// Neither tree may contain the other, nor may the private destination be
	// the installation parent under another spelling or filesystem alias.
	for dir := parent.Name(); ; dir = filepath.Dir(dir) {
		if descriptor.Same(pins[dir], pins[app.Name()]) || descriptor.Same(pins[dir], pins[filepath.Dir(app.Name())]) {
			return errInventory
		}
		if dir == "/" {
			break
		}
	}
	for dir := app.Name(); ; dir = filepath.Dir(dir) {
		if descriptor.Same(pins[dir], pins[parent.Name()]) {
			return errInventory
		}
		if dir == "/" {
			break
		}
	}
	check := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for path, initial := range pins {
			var st unix.Stat_t
			if unix.Lstat(path, &st) != nil || !sameDirectory(st, initial) {
				return errInventory
			}
		}
		for _, f := range []*os.File{app, parent} {
			st, e := descriptor.Stat(int(f.Fd()))
			if e != nil || !sameDirectory(st, pins[f.Name()]) {
				return errInventory
			}
		}
		if e := current(ctx); e != nil {
			return errors.Join(errInventory, e)
		}
		// Recheck after the callback, which may have changed an anchor.
		for path, initial := range pins {
			var st unix.Stat_t
			if unix.Lstat(path, &st) != nil || !sameDirectory(st, initial) {
				return errInventory
			}
		}
		return ctx.Err()
	}
	if err = check(); err != nil {
		return err
	}
	fd, e := unix.Openat(int(parent.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return e
	}
	listing := os.NewFile(uintptr(fd), "listing")
	names, e := listing.Readdirnames(1)
	closeErr := listing.Close()
	if len(names) != 0 || !errors.Is(e, io.EOF) || closeErr != nil {
		return errInventory
	}
	var limits budget
	source := sourceTree{root: app, path: app.Name()}
	if source.entries, err = inventory(ctx, app, app.Name(), &limits); err != nil {
		return err
	}
	if err = preflightSpace(parent, pins[parent.Name()], limits); err != nil {
		return err
	}
	if err = (tree.Measurer{}).Measure(ctx, app.Name(), digest); err != nil {
		return err
	}
	if err = check(); err != nil {
		return err
	}
	out := destination{ctx: ctx, parent: parent, name: appName, guard: check}
	copied, err := source.transfer(ctx, &out)
	if err != nil {
		return err
	}
	if err = check(); err != nil {
		return err
	}
	path := filepath.Join(parent.Name(), appName)
	saved, err := openDirectory(parent, appName, path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, saved.Close()) }()
	got, err := fingerprint(ctx, saved, path, out.saved)
	if err != nil || got != copied {
		return errors.Join(errInventory, err)
	}
	if err = tree.Held(ctx, parent, saved, appName, digest, func(int, string, uint64) error { return nil }); err != nil {
		return err
	}
	if err = (tree.Measurer{}).Measure(ctx, app.Name(), digest); err != nil {
		return err
	}
	if got, err = fingerprint(ctx, app, app.Name(), source.entries); err != nil || got != copied {
		return errors.Join(errInventory, err)
	}
	if err = check(); err != nil {
		return err
	}
	list, err := inventory(ctx, saved, path, &budget{})
	if err != nil || !sameInventory(out.saved, list) {
		return errors.Join(errInventory, err)
	}
	fd, e = unix.Openat(int(parent.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return e
	}
	listing = os.NewFile(uintptr(fd), "listing")
	names, e = listing.Readdirnames(2)
	closeErr = listing.Close()
	if len(names) != 1 || names[0] != appName || (e != nil && !errors.Is(e, io.EOF)) || closeErr != nil {
		return errInventory
	}
	if named, ok := descriptor.Named(int(parent.Fd()), appName, int(saved.Fd())); !ok || !sameDirectory(named, out.saved[0].stat) {
		return errInventory
	}
	if err = accept(saved); err != nil {
		return err
	}
	if err = check(); err != nil {
		return err
	}
	if named, ok := descriptor.Named(int(parent.Fd()), appName, int(saved.Fd())); !ok || !sameDirectory(named, out.saved[0].stat) {
		return errInventory
	}
	return ctx.Err()
}
